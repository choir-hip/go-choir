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
export async function directory(query:string){
  const response=await fetch(query?searchURL(query):'/api/platform/podcast-popular?limit=30',{credentials:'omit',referrerPolicy:'no-referrer'})
  if(!response.ok)throw Error('Directory unavailable')
  return directoryRows(await response.json(),query)
}
export async function episodes(feed:string){
  const url=publicURL(feed)
  if(!url)throw Error('Feed unavailable')
  const response=await fetch(url,{credentials:'omit',referrerPolicy:'no-referrer'})
  if(!response.ok)throw Error('Feed unavailable')
  return episodeRows(await response.text(),feed)
}
