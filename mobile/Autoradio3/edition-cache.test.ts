import {test,expect} from 'bun:test'
import {editionStep, readEdition, readArticle} from './edition-cache.ts'

const row = (id:string) => ({title:id,dek:'Summary',publication_id:id,latest_revision:2,route:{bare:'/pub/texture/'+id,permalink:'/pub/texture/'+id+'/v2'}})
const article = (id:string) => ({route:{...row(id).route,state:'active'},publication:{id,state:'published',title:id},version:{id:id+'-v2',revision:2},artifact:{content:'All the paragraphs.'}})
function setup(){
  const data=new Map<string,string>(), calls:string[]=[]
  const pages:any={front:{stories:[row('lead')],sections:[{id:'world'},{id:'science'}]},world:{stories:[row('lead'),row('two')]},science:{stories:[row('three')]},lead:article('lead'),two:article('two'),three:article('three')}
  const store={get:async(k:string)=>data.get(k)??null,set:async(k:string,v:string)=>{data.set(k,v)},remove:async(k:string)=>{data.delete(k)},keys:async()=>Array.from(data.keys())}
  const get=async(path:string)=>{
    const p=new URL(path,'https://choir.news').searchParams
    const id=p.get('route')?.split('/')[3]||p.get('section')||'front'
    calls.push(id)
    return {status:200,control:'public, max-age=60',value:pages[id]}
  }
  return {store,get,calls,pages,data}
}
test('cold launch reads the front and every section, fetching each version once',async()=>{
  const {store,get,calls}=setup()
  await syncEdition(store,get)
  expect(calls.sort()).toEqual(['front','lead','science','three','two','world'])
  expect((await readEdition(store,'')).stories[0].title).toBe('lead')
  expect((await readEdition(store,'science')).stories[0].title).toBe('three')
  expect((await readArticle(store,row('two').route.permalink)).artifact.content).toBe('All the paragraphs.')
  await expect(readArticle(store,row('two').route.bare+'/v3')).rejects.toThrow()
})
test('a withdrawal, wrong identity or private directive invalidates the previous copy', async()=>{
  const {store,get,pages}=setup()
  await syncEdition(store,get)
  pages.two.publication.state='withdrawn'
  pages.three.version.id='other-v2'
  await syncEdition(store,async path=>({...await get(path),control:path.includes('lead')?'public, no-store':'public'}))
  for(const id of ['lead','two','three']) await expect(readArticle(store,row(id).route.permalink)).rejects.toThrow()
})
test('loss of connectivity retains a completed edition and a refresh prunes old titles',async()=>{
  const {store,get,pages}=setup()
  await syncEdition(store,get)
  await expect(syncEdition(store,async()=>{throw Error('offline')})).rejects.toThrow()
  expect((await readEdition(store,'world')).stories.length).toBe(2)
  pages.front.sections=[]
  await syncEdition(store,get)
  await expect(readEdition(store,'world')).rejects.toThrow()
  await expect(readArticle(store,row('two').route.permalink)).rejects.toThrow()
})
async function syncEdition(store:Parameters<typeof editionStep>[0], get:Parameters<typeof editionStep>[1]){
  let cursor=''
  do { cursor=await editionStep(store,get,cursor) } while(cursor)
}

test('Radio bare links open only the saved revision and retain typed document content', async()=>{
  const {store,get,pages}=setup()
  const doc={schema:'choir.texture_doc.v4',doc:{content:[{type:'paragraph'}]}}
  Object.assign(pages.two.artifact,{body_doc:doc})
  await syncEdition(store,get)
  expect((await readArticle(store,row('two').route.bare)).artifact).toMatchObject({body_doc:doc})
  await expect(readArticle(store,row('two').route.bare+'/v1')).rejects.toThrow()
})
test('the Exact mutation cursor stays small for an entire edition',async()=>{
  const {store,get,pages}=setup()
  const rows=Array.from({length:100},(_,i)=>row('long-name-'+i+'z'.repeat(80)))
  pages.front.stories=rows
  expect((await editionStep(store,get,'')).length).toBeLessThan(512)
})
test('a failed section refresh does not mix the new front with the old article index',async()=>{
  const {store,get,pages}=setup()
  await syncEdition(store,get)
  pages.front.stories=[row('replacement')]
  await expect(syncEdition(store,async path=>{
    if(path.includes('section=')) throw Error('offline')
    return get(path)
  })).rejects.toThrow()
  expect((await readEdition(store,'')).stories[0].title).toBe('lead')
})
test('live no-store lists are discovery only, saved labels come from the pinned article',async()=>{
  const {store,get,pages,data}=setup()
  pages.front.stories[0].title='Live-only title'
  await syncEdition(store,async path=>({...await get(path),control:path.includes('/front?')?'no-store':'public, max-age=60'}))
  expect((await readEdition(store,'')).stories[0].title).toBe('lead')
  expect([...data.values()].join('')).not.toContain('Live-only title')
})
test('do not save private variants or immediately stale article responses',async()=>{
  for(const flags of [{vary:'*'},{cookie:'yes'},{control:'public, max-age=0'},{control:'public, s-maxage=0'}]){
    const {store,get}=setup()
    await syncEdition(store,async path=>({...await get(path),...flags}))
    expect((await readEdition(store,'')).stories).toHaveLength(0)
  }
})
test('a rejected article followed by a temporary failure leaves the prior issue intact',async()=>{
  for(const status of [408,425,429,503]){
    const {store,get,pages}=setup()
    await syncEdition(store,get)
    pages.lead.publication.state='withdrawn'
    pages.two.artifact.content='Uncommitted change'
    await expect(syncEdition(store,async path=>path.includes('three')?{status,value:null,control:''}:get(path))).rejects.toThrow()
    expect((await readArticle(store,row('lead').route.permalink)).publication.state).toBe('published')
    expect((await readArticle(store,row('two').route.permalink)).artifact.content).toBe('All the paragraphs.')
  }
})
test('advertised sections retain labels and nested names never enter storage paths',async()=>{
  const {store,get,pages,data}=setup()
  pages.front.sections=[{id:'world/europe',label:'Europe'},{id:'tech_ai',label:'Technology'}]
  pages['world/europe']=pages.world
  pages.tech_ai=pages.science
  await syncEdition(store,get)
  expect((await readEdition(store,'')).sections).toEqual(pages.front.sections)
  expect((await readEdition(store,'world/europe')).stories.length).toBe(2)
  expect(Array.from(data.keys()).some(k=>k.includes('/'))).toBe(false)
  await expect(readEdition(store,'../world')).rejects.toThrow()
})

test('Paper refresh cannot drop a completed step while the live front is pending',async()=>{
  const contract=await Bun.file(new URL('./app.contract',import.meta.url)).text()
  const completion=contract.split('  action savedStep:')[1].split('  action fetchPage:')[0]
  expect(completion).not.toContain('editionKey')
  expect(completion).toContain('editionCursor = editionResult')
  expect(contract).toMatch(/action fetchPage:\s+if editionJob != editionKey:\s+editionCursor = ""/)
})
