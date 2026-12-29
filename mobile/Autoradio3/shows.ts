import {decodePopular,decodeSearch,searchURL,episodeKey} from '../AutoradioLab/podcast-model.ts'
import {parseFeed} from '../AutoradioLab/podcast-feed.ts'

function publicURL(value:string){
  try{
    const u=new URL(value)
    return u.protocol==='https:' && !u.username && !u.password ? u.href : ''
  }catch{return ''}
}
export function directoryRows(body:unknown,query:string){
  if(!body || typeof body!=='object'||!Array.isArray((body as Record<string,unknown>)[query?'results':'feeds']))throw Error('Directory unavailable')
  return (query?decodeSearch(body):decodePopular(body)).map(s=>({title:s.title,feed:publicURL(s.feedURL),author:s.author})).filter(s=>s.feed)
}
export function episodeMedia(record:string){
  return record.startsWith('episode:')?publicURL(record.slice(8)):''
}
export function episodeRows(text:string,feed:string){
  const parsed=parseFeed(text,feed,0)
  return parsed.episodes.map(e=>{
    const url=publicURL(e.enclosureURL)
    return {id:episodeKey(feed,e.id),title:e.title,dek:e.notes,show:parsed.show.title,
      episodeTitle:e.title,route:feed,record:url?'episode:'+url:'',durationSeconds:e.duration??0,
      start:0,end:e.duration??0,articleRevision:0,clipVersion:0,quote:''}
  })
}
// Same publisher budget as AutoradioLab/podcast.ts. Check bytes before decoding.
const maxBytes=25_000_000
export async function readPublisher(response:Response){
  const reader=response.body?.getReader()
  if(!reader)throw Error('Missing response')
  try{
    if(!response.ok)throw Error('Publisher unavailable')
    if(Number(response.headers.get('content-length'))>maxBytes)throw Error('Response too large')
    const decoder=new TextDecoder()
    let bytes=0,text=''
    for(;;){
      const {value,done}=await reader.read()
      if(done)return text+decoder.decode()
      bytes+=value.byteLength
      if(bytes>maxBytes)throw Error('Response too large')
      text+=decoder.decode(value,{stream:true})
    }
  }catch(error){
    await reader.cancel().catch(()=>{})
    throw error
  }finally{reader.releaseLock()}
}
// One request per shared resource. Exact sends the inactive value on close.
function loader(){
  let current:AbortController|undefined
  return async (url:string)=>{
    current?.abort()
    if(!url)return ''
    const controller=current=new AbortController()
    const timer=setTimeout(()=>controller.abort(),15000)
    try{
      return await readPublisher(await fetch(url,{credentials:'omit',referrerPolicy:'no-referrer',signal:controller.signal}))
    }finally{
      clearTimeout(timer)
      if(current===controller)current=undefined
    }
  }
}
const browse=loader(),readFeed=loader()
export async function directory(query:string,active:boolean){
  const text=await browse(active?(query?searchURL(query):'/api/platform/podcast-popular?limit=30'):'')
  return active?directoryRows(JSON.parse(text),query):[]
}
export async function episodes(feed:string){
  const text=await readFeed(publicURL(feed))
  if(!feed)return []
  if(!text)throw Error('Feed unavailable')
  return episodeRows(text,feed)
}
