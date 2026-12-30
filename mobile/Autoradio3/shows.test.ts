// Reject credentials and unsafe feeds, surface unavailable episodes, preserve
// the show's identity and never treat a failed directory as an empty library.
import {test,expect} from 'bun:test'
import {directoryRows,episodeRows,episodeMedia} from './shows.ts'
test('directory keeps safe feeds once',()=>{
  const row={title:'News',feed_url:'https://example.org/news'}
  expect(directoryRows({feeds:[row,row,{...row,feed_url:'http://example.org/bad'},{...row,feed_url:'https://u:p@example.org/private'}]},'')).toEqual([{title:'News',feed:row.feed_url,author:''}])
  expect(directoryRows({results:[{collectionName:'Talk',feedUrl:row.feed_url,artistName:'Host'}]},'Talk')[0].author).toBe('Host')
  expect(()=>directoryRows({},'')).toThrow()
})
test('episodes preserve publisher identity and unavailable rows',()=>{
  const feed='https://news.example/rss'
  const xml='<rss><channel><title>News</title><item><guid>a</guid><title>One</title><enclosure url="https://news.example/1.mp3" type="audio/mpeg"/></item><item><guid>b</guid><title>Two</title><enclosure url="http://news.example/2.mp3"/></item></channel></rss>'
  const episodes=episodeRows(xml,feed)
  expect(episodes.length).toBe(2)
  expect(episodeMedia(episodes[0].record)).toBe('https://news.example/1.mp3')
  expect(episodes[1].record).toBe('')
  expect(episodes[0].id).not.toBe(episodeRows(xml,feed+'2')[0].id)
  expect(episodeMedia('episode:javascript:alert(1)')).toBe('')
  expect(()=>episodeRows('<html/>',feed)).toThrow()
})

import {readPublisher,episodes} from './shows.ts'
test('publisher limits apply to both declared and streamed bytes',async()=>{
 for(const response of [new Response('tiny',{headers:{'content-length':'25000001'}}),new Response(new Uint8Array(25000001))]){
  await expect(readPublisher(response)).rejects.toThrow('large')
  expect(response.body?.locked).toBe(false)
 }
})
test('leaving the feed aborts the pending request',async()=>{
 const prior=globalThis.fetch
 try{
  globalThis.fetch=async(_,init)=>new Promise((_,reject)=>init?.signal?.addEventListener('abort',()=>reject(Error('aborted'))))
  const pending=episodes('https://publisher.example/rss')
  await episodes('')
  await expect(pending).rejects.toThrow('aborted')
 }finally{globalThis.fetch=prior}
})

// Transcript lookup must not cross a feed, play audio, or convert a missing
// transcript into an empty transcript. Decoder matches the Exact 2 route.
import {readTranscript,showPage} from './shows.ts'
test('publisher description and episode notes remain separate, transcript keys use the original guid',async()=>{
 const feed='https://publisher.example/news'
 const show=showPage('<rss><channel><title>News</title><description>Daily digest</description><item><title>Today</title><guid>a/b &amp; c</guid><description>Full notes</description></item></channel></rss>',feed)
 expect(show.summary).toBe('Daily digest')
 expect(show.rows[0].dek).toBe('Full notes')
 let calls=0
 const request=async (url:string,opts:RequestInit)=>{
   calls++
   const params=new URL(url).searchParams
   expect(params.get('guid')).toBe('a/b & c')
   expect(params.get('feed')).toBe(feed)
   expect(opts.redirect).toBe('error')
   return Response.json({episode:{duration_seconds:42},blocks:[{start:8,text:'Verse'},{start:8,text:'Second'},{start:-2,text:'bad'}]})
 }
 const key=show.rows[0].id
 expect((await readTranscript(feed,key,request)).rows).toEqual([{ordinal:0,start:8,text:'Verse'},{ordinal:1,start:8,text:'Second'}])
 expect((await readTranscript(feed+'2',key,request)).rows).toEqual([])
 expect(calls).toBe(1)
 expect((await readTranscript(feed,key,async()=>new Response(null,{status:404}))).rows).toEqual([])
})

import {latestEpisodes} from './shows.ts'
test('latest episodes use dates, never enclosures, and retain healthy shows on partial failure',async()=>{
 const rows=await latestEpisodes([{feed:'https://example.org/a'},{feed:'https://example.org/b'}],async url=>{
   if(url==='https://example.org/b')throw Error('offline')
   expect(url).toBe('https://example.org/a')
   return new Response('<rss><channel><title>Birds</title><item><title>April</title><pubDate>2026-04-01</pubDate></item><item><title>May</title><pubDate>2026-05-01</pubDate></item></channel></rss>')
 })
 expect(rows.items.map(r=>r.title)).toEqual(['May','April'])
 expect(rows.failed).toBe(1)
})

test('a publisher that never responds is cancelled at the 15 second deadline',async()=>{
 const priorFetch=globalThis.fetch, priorTimeout=AbortSignal.timeout
 const deadline=new AbortController()
 let delay=0
 try{
  AbortSignal.timeout=ms=>{delay=ms;return deadline.signal}
  globalThis.fetch=async(_,init)=>new Promise((_,reject)=>init?.signal?.addEventListener('abort',()=>reject(Error('expired'))))
  const pending=episodes('https://publisher.example/rss')
  expect(delay).toBe(15000)
  deadline.abort()
  await expect(pending).rejects.toThrow('expired')
 }finally{globalThis.fetch=priorFetch;AbortSignal.timeout=priorTimeout}
})

import {startTimeout as startWebTimeout} from './timeout-web.ts'
import {startTimeout as startHostTimeout,waitDelay as hostWaitDelay,withDeadline as hostWithDeadline} from './timeout-host.ts'
test('web timeout clears on completion and native timeout safely omits missing AbortSignal.timeout',async()=>{
 const priorSet=globalThis.setTimeout, priorClear=globalThis.clearTimeout
 let cleared=0
 try{
  globalThis.setTimeout=(()=>42 as unknown as ReturnType<typeof setTimeout>) as typeof setTimeout
  globalThis.clearTimeout=((id:unknown)=>{if(id===42)cleared++}) as typeof clearTimeout
  const clear=startWebTimeout(new AbortController(),15000)
  clear()
  expect(cleared).toBe(1)
 }finally{globalThis.setTimeout=priorSet;globalThis.clearTimeout=priorClear}

 const priorTimeout=AbortSignal.timeout
 try{
  ;(AbortSignal as unknown as {timeout?:unknown}).timeout=undefined
  expect(hostWithDeadline(15000)).toEqual({})
  const clear=startHostTimeout(new AbortController(),15000)
  clear()
  await hostWaitDelay(350)
 }finally{AbortSignal.timeout=priorTimeout}
})
