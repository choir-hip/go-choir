import {decodePopular,decodeSearch,searchURL,episodeKey,parseEpisodeKey,decodeTranscript} from '../AutoradioLab/podcast-model.ts'
import {parseFeed} from '../AutoradioLab/podcast-feed.ts'
import {startTimeout,withDeadline} from './timeout-host.ts'

function publicURL(value:string){
  try{
    const u=new URL(value)
    return u.protocol==='https:' && !u.username && !u.password ? u.href : ''
  }catch{return ''}
}
export function directoryRows(body:unknown,query:string){
  const rows=body as {results?:unknown,feeds?:unknown}|null
  if(!Array.isArray(query?rows?.results:rows?.feeds))throw Error('Directory unavailable')
  return (query?decodeSearch(body):decodePopular(body)).map(s=>({title:s.title,feed:publicURL(s.feedURL),author:s.author})).filter(s=>s.feed)
}
export function episodeMedia(record:string){
  return record.startsWith('episode:')?publicURL(record.slice(8)):''
}
export function episodeRows(text:string,feed:string){
  return showPage(text,feed).rows
}
export function showPage(text:string,feed:string){
  const parsed=parseFeed(text,feed,0)
  const rows=parsed.episodes.map(e=>{
    const url=publicURL(e.enclosureURL)
    return {id:episodeKey(feed,e.id),title:e.title,dek:e.notes,show:parsed.show.title,
      episodeTitle:e.title,route:feed,record:url?'episode:'+url:'',durationSeconds:e.duration??0,
      start:0,end:e.duration??0,articleRevision:0,clipVersion:0,quote:''}
  })
  return {rows,summary:parsed.show.summary,author:parsed.show.author}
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
    const clear=startTimeout(controller,15_000)
    try{
      return await readPublisher(await fetch(url,{credentials:'omit',referrerPolicy:'no-referrer',signal:controller.signal}))
    }finally{
      clear()
      if(current===controller)current=undefined
    }
  }
}
import {publicDirectory} from './account-http.ts'
const readFeed=loader()
export async function directory(query:string,active:boolean){
  if(!active)return []
  const reply=await publicDirectory(query?searchURL(query):'https://choir.news/api/platform/podcast-popular?limit=30')
  if(!reply.ok)throw Error('Directory unavailable')
  const text=await reply.text()
  if(new TextEncoder().encode(text).length>maxBytes)throw Error('Directory too large')
  return directoryRows(JSON.parse(text),query)
}
export async function episodes(feed:string){
  const text=await readFeed(publicURL(feed))
  if(!feed)return {rows:[],summary:'',author:''}
  if(!text)throw Error('Feed unavailable')
  return showPage(text,feed)
}

// Same authenticated, read-only platform transcript as Exact 2. The feed
// never supplies the request origin. Opening notes must not start playback.
export async function readTranscript(feed:string,key:string,get:typeof fetch=fetch){
  const episode=parseEpisodeKey(key)
  const empty={seconds:0,rows:[] as {ordinal:number,start:number,text:string}[]}
  if(!episode||episode.feed!==feed||!publicURL(feed))return empty
  const url='https://choir.news/api/platform/podcast-transcript?'+new URLSearchParams({feed,guid:episode.id})
  const response=await get(url,{credentials:'include',redirect:'error',cache:'no-store',referrerPolicy:'no-referrer',...withDeadline(15000)})
  if(!response.ok)return empty
  const transcript=decodeTranscript(JSON.parse(await readPublisher(response)))
  return transcript?{seconds:transcript.durationSeconds??0,rows:transcript.blocks.map(({start,text},ordinal)=>({ordinal,start,text}))}:empty
}

let latestRead:AbortController|undefined
export async function latestEpisodes(followed:{feed:string}[],get:typeof fetch=fetch){
 latestRead?.abort()
 const controller=latestRead=new AbortController()
 const items:{id:string,feed:string,title:string,show:string,at:number}[]=[]
 let failed=0
 // Parse one publisher at a time so a large subscription list never
 // buffers all its XML documents at once.
 for(const row of followed){
   if(controller.signal.aborted)break
   const feed=publicURL(row.feed)
   if(!feed)continue
   const req=new AbortController()
   const onOuter=()=>req.abort()
   controller.signal.addEventListener('abort',onOuter,{once:true})
   const clear=startTimeout(req,15_000)
   try{
     const response=await get(feed,{credentials:'omit',referrerPolicy:'no-referrer',signal:req.signal})
     const parsed=parseFeed(await readPublisher(response),feed,0)
     for(const e of parsed.episodes)items.push({id:episodeKey(feed,e.id),feed,title:e.title,show:parsed.show.title,at:e.published??0})
   }catch{failed++}finally{
     clear()
     controller.signal.removeEventListener('abort',onOuter)
   }
 }
 return {items:items.sort((a,b)=>b.at-a.at),failed}
}
