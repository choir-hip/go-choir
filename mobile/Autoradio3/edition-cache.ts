import {normalizeResolved,type ResolvedStoryData} from './story-cache.ts'
import { verifiedRevision } from './publication-route.ts'
export const prefix='edition1.'
type Store={get(key:string):Promise<string|null>, set(key:string,value:string):Promise<void>,remove(key:string):Promise<void>,keys():Promise<string[]>}
type Reply={status:number,control:string,value:unknown,vary?:string,cookie?:string}
type Get=(path:string)=>Promise<Reply>
type Pin={publication_id:string,latest_revision:number,route:{bare:string,permalink:string},revision_id?:string|null}
type Optional<T>=T|null
type Feed={edition_id:Optional<string>,next_cursor:Optional<string>,sections:Optional<{id:string,label:string}[]>,stories:(Omit<Pin,'revision_id'> & {
  title:string,dek:string,is_lead:Optional<boolean>,revision_id:Optional<string>,
  image_url:Optional<string>,image_alt:Optional<string>,image_provenance:ResolvedStoryData['image_provenance'],
  updated_at:Optional<string>,version_count:Optional<number>,prominence:Optional<number>,source_count:Optional<number>,words:Optional<number>,
  promo:Optional<boolean>,section:Optional<string>,sections:Optional<string[]>,entities:Optional<{id:string,label:string}[]>
})[]}
type Article={publication:{title:string,id:string,state:string},route:{bare:string,permalink:string,state:string},version:{revision:number,id:string},artifact:{content:string}}
type Index={slot:number,routes:Pin[],pages:string[]}
type Plan=Index & {sections:string[],chunks:number,lists:{section:string,links:string[]}[]}
type Saved={pin:Pin,title:string,dek:string}
type Work={pins:Pin[],saved:Saved[]}
const root='/api/platform/publications/'
const pageKey=(slot:number,section:string)=>prefix+'page.'+slot+'.'+section
export const workPrefix='pendingEdition.'
const pendingKey=workPrefix+'pending'
const chunkKey=(n:number)=>workPrefix+'queue.'+n
const indexKey=prefix+'index'
const articleKey=(pin:Pin)=>prefix+'article.'+pin.publication_id+'-v'+pin.latest_revision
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
  if(!/^[a-zA-Z0-9_-]{0,100}$/.test(section)) throw Error('Invalid section')
  const index:Index=await load(store,indexKey)
  if(!index.pages.includes(section)) throw Error('Section not saved')
  return load(store,pageKey(index.slot,section))
}
export async function readArticle(store:Store,route:string):Promise<Article>{
  const pin=(await load(store,indexKey) as Index).routes.find(p=>p.route.permalink===route||p.route.bare===route)
  if(!pin||!valid(pin)) throw Error('Version not saved')
  const view=await load(store,articleKey(pin))
  if(!matches(view,pin)) throw Error('Invalid saved version')
  return view
}
// Return to Exact after each HTTP operation. A connection change can interrupt
// the next step without holding a multi-minute worker invocation open.
export async function editionStep(store:Store,get:Get,cursor:string):Promise<string>{
  if(!cursor||cursor.startsWith('page.')){
    const plan:Plan=cursor?await load(store,pendingKey):{
      sections:[''],routes:[],pages:[],chunks:0,lists:[],
      slot:JSON.parse(await store.get(indexKey)??'null')?.slot===1?0:1,
    }
    const id=plan.sections.shift()!
    const reply=await get(root+'front?limit=100'+(id?'&section='+encodeURIComponent(id)+'&cursor=':''))
    const page=reply.value as Feed
    if(reply.status>=500 || reply.status===429) throw Error('Temporary edition failure')
    // A live list is navigation only. Never persist its response, title,
    // summary or images. Session work holds the requested revision links.
    if(reply.status!==200||!Array.isArray(page?.stories)||/\bprivate\b/i.test(reply.control)){
      if(!id){
        for(const key of await store.keys()) if(key.startsWith(prefix)) await store.remove(key)
        return ''
      }
    }else{
      if(!id) plan.sections=Array.from(new Set((page.sections??[]).map(s=>s.id).filter(s=>/^[a-zA-Z0-9_-]{1,100}$/.test(s))))
      const seen=new Set(plan.routes.map(p=>p.route.permalink))
      const chunk:Pin[]=[]
      for(const pin of page.stories){
        if(!valid(pin)||seen.has(pin.route.permalink)) continue
        const {publication_id,latest_revision,route}=pin
        chunk.push({publication_id,latest_revision,route})
        seen.add(route.permalink)
      }
      if(chunk.length){
        await store.set(chunkKey(plan.chunks),JSON.stringify({pins:chunk,saved:[]}))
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
    const {pins,saved}:Work=await load(store,chunkKey(chunk))
    const pin=pins.at(position)!
    const key=articleKey(pin)
    const reply=await get(root+'resolve?route='+encodeURIComponent(pin.route.permalink))
    if(reply.status>=500||reply.status===429) throw Error('Temporary article failure')
    if(allowed(reply)&&matches(reply.value as Article,pin)){
      const view=normalizeResolved(reply.value as Article)
      const title=view.publication.title
      const dek=view.artifact.render_model.find(b=>b.text&&!b.text.startsWith('#'))?.text??view.artifact.content
      saved.push({pin,title,dek:dek.slice(0,400)})
      await store.set(key,JSON.stringify(reply.value))
      await store.set(chunkKey(chunk),JSON.stringify({pins,saved}))
    }else await store.remove(key)
    if(position+1<pins.length) return [chunk,position+1,total].join(':')
    if(chunk+1<total) return [chunk+1,0,total].join(':')
  }
  // Commit page visibility and the matching revision index in one atomic write.
  const {slot,pages,lists,chunks}:Plan=await load(store,pendingKey)
  const copies=new Map<string,Saved>()
  for(let i=0;i<chunks;i++){
    const work:Work=await load(store,chunkKey(i))
    for(const saved of work.saved) copies.set(saved.pin.route.permalink,saved)
    await store.remove(chunkKey(i))
  }
  const routes=Array.from(copies.values()).map(s=>s.pin)
  const sections=pages.filter(id=>!!id).map(id=>({id,label:id==='us'?'US':id.charAt(0).toUpperCase()+id.slice(1)}))
  for(const list of lists){
    const stories=[]
    for(const link of list.links){
      const copy=copies.get(link)
      if(copy) stories.push({...copy.pin,title:copy.title,dek:copy.dek,section:list.section})
    }
    await store.set(pageKey(slot,list.section),JSON.stringify({stories,sections,next_cursor:''}))
  }
  await store.remove(pendingKey)
  await store.set(indexKey,JSON.stringify({slot,routes,pages}))
  const keep=new Set([indexKey,...pages.map(id=>pageKey(slot,id)),...routes.map(articleKey)])
  for(const key of await store.keys()) if(key.startsWith(prefix)&&!keep.has(key)) await store.remove(key)
  return ''
}
