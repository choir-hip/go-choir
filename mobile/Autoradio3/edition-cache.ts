import {normalizeResolved,type ResolvedStoryData} from './story-cache.ts'
import { verifiedRevision } from './publication-route.ts'
export const prefix='edition1.'
type Store={get(key:string):Promise<string|null>, set(key:string,value:string):Promise<void>,remove(key:string):Promise<void>,keys():Promise<string[]>}
type Reply={status:number,control:string,value:unknown,vary?:string,cookie?:string}
type Get=(path:string)=>Promise<Reply>
type Pin={publication_id:string,latest_revision:number,route:{bare:string,permalink:string},revision_id?:string|null}
type Optional<T>=T|null
type Feed={edition_id:Optional<string>,edition_published_at:Optional<string>,next_cursor:Optional<string>,sections:Optional<{id:string,label:string}[]>,stories:(Omit<Pin,'revision_id'> & {
  title:string,dek:string,is_lead:Optional<boolean>,revision_id:Optional<string>,
  image_url:Optional<string>,image_alt:Optional<string>,image_provenance:ResolvedStoryData['image_provenance'],
  updated_at:Optional<string>,version_count:Optional<number>,prominence:Optional<number>,source_count:Optional<number>,words:Optional<number>,
  promo:Optional<boolean>,section:Optional<string>,sections:Optional<string[]>,entities:Optional<{id:string,label:string}[]>
})[]}
type Article={publication:{title:string,id:string,state:string},route:{bare:string,permalink:string,state:string},version:{revision:number,id:string},artifact:{content:string}}
type Index={slot:number,routes:Pin[],pages:string[]}
type Plan=Index & {sections:string[],labels:{id:string,label:string}[],chunks:number,lists:{section:string,links:string[]}[]}
type Saved={pin:Pin,title:string,dek:string}
type Work={slot:number,pins:Pin[],saved:Saved[]}
const root='/api/platform/publications/'
const sectionID=(s:string)=>typeof s==='string' && s.length<=100 && s.split('/').every(part=>/^[a-zA-Z0-9_-]+$/.test(part))
const pageKey=(slot:number,section:string)=>prefix+'page.'+slot+'.'+section.replaceAll('/',':')
const temporary=(status:number)=>status>=500 || [408,425,429].includes(status)
export const workPrefix='pendingEdition.'
const pendingKey=workPrefix+'pending'
const chunkKey=(n:number)=>workPrefix+'queue.'+n
const indexKey=prefix+'index'
const articleKey=(slot:number,pin:Pin)=>prefix+'article.'+slot+'.'+pin.publication_id+'-v'+pin.latest_revision
function valid(pin:Pin){
  return !!pin?.route && /^[a-zA-Z0-9_-]{1,120}$/.test(pin.publication_id||'') &&
    (!pin.revision_id || pin.revision_id===pin.publication_id+'-v'+pin.latest_revision) &&
    verifiedRevision(pin.route.bare,pin.route.permalink,pin.latest_revision)>0
}
function matches(view:Article,pin:Pin){
  return valid(pin) && view?.route?.state==='active' && view.route.bare===pin.route.bare &&
    view.route.permalink===pin.route.permalink && view.publication?.state==='published' &&
    view.publication.id===pin.publication_id && view.version?.revision===pin.latest_revision &&
    view.version.id===pin.publication_id+'-v'+pin.latest_revision && !!view.artifact
}
function allowed(reply:Reply){
  const directives=reply.control.toLowerCase().split(',').map(x=>x.trim().split('=')[0])
  return reply.status===200 && !reply.cookie && !reply.vary?.split(',').some(v=>v.trim()==='*') &&
    !/(?:^|,)\s*(?:s-maxage|max-age)\s*=\s*"?0+"?\s*(?:,|$)/i.test(reply.control) && directives.includes('public') &&
    !directives.some(d=>['private','no-store','no-cache','must-revalidate'].includes(d))
}
async function load(store:Store,key:string){
  const json=await store.get(key)
  if(!json) throw Error('Not saved')
  return JSON.parse(json)
}
export async function readEdition(store:Store,section:string):Promise<Feed>{
  if(section && !sectionID(section)) throw Error('Invalid section')
  const index:Index=await load(store,indexKey)
  if(!index.pages.includes(section)) throw Error('Section not saved')
  const saved=await load(store,pageKey(index.slot,section))
  return {edition_id:null,edition_published_at:null,...saved}
}
export async function readArticle(store:Store,route:string):Promise<Article>{
  const index:Index=await load(store,indexKey)
  const pin=index.routes.find(p=>p.route.permalink===route||p.route.bare===route)
  if(!pin||!valid(pin)) throw Error('Version not saved')
  const view=await load(store,articleKey(index.slot,pin))
  if(!matches(view,pin)) throw Error('Invalid saved version')
  return view
}
// Return to Exact after each HTTP operation. A connection change can interrupt
// the next step without holding a multi-minute worker invocation open.
export async function editionStep(store:Store,get:Get,cursor:string):Promise<string>{
  if(!cursor||cursor.startsWith('page.')){
    const plan:Plan=cursor?await load(store,pendingKey):{
      sections:[''],labels:[],routes:[],pages:[],chunks:0,lists:[],
      slot:JSON.parse(await store.get(indexKey)??'null')?.slot===1?0:1,
    }
    const id=plan.sections.shift()!
    const reply=await get(root+'front?limit=100'+(id?'&section='+encodeURIComponent(id)+'&cursor=':''))
    const page=reply.value as Feed
    if(temporary(reply.status)) throw Error('Temporary edition failure')
    // A live list is navigation only. Never persist its response, title,
    // summary or images. Session work holds the requested revision links.
    if(reply.status!==200||!Array.isArray(page?.stories)||/\bprivate\b/i.test(reply.control)){
      if(!id){
        for(const key of await store.keys()) if(key.startsWith(prefix)) await store.remove(key)
        return ''
      }
    }else{
      if(!id){
        for(const section of page.sections??[]){
          if(!sectionID(section.id)||plan.sections.includes(section.id))continue
          plan.sections.push(section.id)
          plan.labels.push({id:section.id,label:section.label||section.id})
        }
      }
      const seen=new Set(plan.routes.map(p=>p.route.permalink))
      const chunk:Pin[]=[]
      for(const pin of page.stories){
        if(!valid(pin)||seen.has(pin.route.permalink)) continue
        const {publication_id,latest_revision,route}=pin
        chunk.push({publication_id,latest_revision,route})
        seen.add(route.permalink)
      }
      if(chunk.length){
        await store.set(chunkKey(plan.chunks),JSON.stringify({slot:plan.slot,pins:chunk,saved:[]}))
        plan.chunks++
        plan.routes=plan.routes.concat(chunk)
      }
      plan.pages.push(id)
      plan.lists.push({section:id,links:page.stories.filter(valid).map(p=>p.route.permalink)})
    }
    await store.set(pendingKey,JSON.stringify(plan))
    if(plan.sections.length) return 'page.'+plan.sections.length
    if(plan.chunks) return '0:0:'+plan.chunks
  }else{
    const [chunk,position,total]=cursor.split(':').map(Number)
    const {slot,pins,saved}:Work=await load(store,chunkKey(chunk))
    const pin=pins.at(position)!
    const key=articleKey(slot,pin)
    const reply=await get(root+'resolve?route='+encodeURIComponent(pin.route.permalink))
    if(temporary(reply.status)) throw Error('Temporary article failure')
    if(allowed(reply)&&matches(reply.value as Article,pin)){
      const view=normalizeResolved(reply.value as Article)
      const title=view.publication.title
      const dek=view.artifact.render_model.find(b=>b.text&&!b.text.startsWith('#'))?.text??view.artifact.content
      saved.push({pin,title,dek:dek.slice(0,400)})
      await store.set(key,JSON.stringify(reply.value))
      await store.set(chunkKey(chunk),JSON.stringify({slot,pins,saved}))
    }
    if(position+1<pins.length) return [chunk,position+1,total].join(':')
    if(chunk+1<total) return [chunk+1,0,total].join(':')
  }
  // Commit page visibility and the matching revision index in one atomic write.
  const {slot,pages,lists,chunks,labels}:Plan=await load(store,pendingKey)
  const copies=new Map<string,Saved>()
  for(let i=0;i<chunks;i++){
    const work:Work=await load(store,chunkKey(i))
    for(const saved of work.saved) copies.set(saved.pin.route.permalink,saved)
    await store.remove(chunkKey(i))
  }
  const routes=Array.from(copies.values()).map(s=>s.pin)
  const sections=labels.filter(section=>pages.includes(section.id))
  for(const list of lists){
    const stories=[]
    for(const link of list.links){
      const copy=copies.get(link)
      if(copy) stories.push({...copy.pin,title:copy.title,dek:copy.dek,section:list.section})
    }
    await store.set(pageKey(slot,list.section),JSON.stringify({edition_id:null,edition_published_at:null,stories,sections,next_cursor:''}))
  }
  await store.remove(pendingKey)
  await store.set(indexKey,JSON.stringify({slot,routes,pages}))
  const keep=new Set([indexKey,...pages.map(id=>pageKey(slot,id)),...routes.map(pin=>articleKey(slot,pin))])
  for(const key of await store.keys()) if(key.startsWith(prefix)&&!keep.has(key)) await store.remove(key)
  return ''
}
