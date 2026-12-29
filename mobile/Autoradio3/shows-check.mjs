// Exercise the real launcher, feed parser and shared queue with intercepted
// publishers. Opening a show must never request an enclosure by itself.
import assert from 'node:assert/strict'
export async function showsCheck(page,base){
 const id=name=>page.getByTestId(name)
 const feed='https://publisher.example/rss'
 const popular='**/api/platform/podcast-popular**'
 const media='https://publisher.example/test.mp3'
 const captions='**/api/platform/podcast-transcript?*'
 const session='**/auth/session'
 const signed=r=>r.fulfill({json:{authenticated:true,user:{id:'listener',email:'listener@example.invalid'}}})
 await page.route(session,signed)
 await page.route(captions,r=>r.fulfill({json:{episode:{duration_seconds:20},blocks:[{start:0,text:'Welcome'},{start:7,text:'Garden notes'}]}}))
 let requests=0
 await page.route(popular,r=>r.fulfill({json:{feeds:[{feed_url:feed,title:'Public radio'}]}}))
 await page.route(feed,r=>r.fulfill({contentType:'application/rss+xml',body:'<rss><channel><title>Public radio</title><description>Voices from home</description><item><title>Episode one</title><guid>one</guid><itunes:duration>20</itunes:duration><description>Notes from the studio</description><enclosure url="'+media+'" type="audio/mpeg"/></item><item><title>Unavailable</title></item></channel></rss>'}))
 await page.route(media,r=>{requests++;return r.abort()})
 try{
  await page.setViewportSize({width:1440,height:900})
  await page.goto(base)
  const launch=async tile=>{
    await id('bar-mark').click()
    await id('menu-'+tile).click()
  }
  await launch('podcasts')
  await id('show-0').waitFor()
  await id('bar-mark').click()
  await id('launcher-search').fill('Autoradio')
  await id('launcher-hit').filter({hasText:'Autoradio'}).first().click()
  await page.waitForURL(url=>url.pathname===new URL(base).pathname)
  await id('frame-shows').waitFor()
  await page.reload()
  await id('radio-page').waitFor()
  await launch('podcasts')
  await id('show-0').click()
  await id('show-episode-0').waitFor()
  await launch('paper')
  await id('frame-paper').waitFor()
  await launch('podcasts')
  await id('show-episode-0').waitFor()
  assert.equal(await id('frame-shows').count(),1)
  const depth=name=>id('frame-'+name).evaluate(el=>Number(getComputedStyle(el).zIndex))
  assert.ok(await depth('shows')>await depth('paper')&&await depth('paper')>await depth('home'))
  await id('minimize-shows').click()
  await id('size-paper').waitFor()
  await id('bar-mark').click()
  await id('dock-open-shows').click()
  await id('size-shows').waitFor()
  await id('show-episode-0').waitFor()
  await id('close-shows').click()
  await id('frame-shows').waitFor({state:'detached'})
  await id('move-paper').waitFor()
  assert.equal(new URL(page.url()).pathname,new URL(base+'paper').pathname)
  await id('close-paper').click()
  await id('frame-paper').waitFor({state:'detached'})
  assert.equal(await id('frame-shows').count(),0)
  await page.setViewportSize({width:390,height:844})
  await page.goto(base)
  await id('bar-mark').click()
  await id('menu-podcasts').click()
  const yt='**/api/platform/youtube/**'
  let searches=0,connected=false,redeems=0,removals=0
  await page.route(yt,r=>{
    const u=new URL(r.request().url())
    if(u.pathname.endsWith('/status'))return r.fulfill({json:{configured:true,connected,channel_title:'Listener'}})
    if(u.pathname.endsWith('/scoped/connect/start'))return r.fulfill({json:{authorize_url:'https://accounts.google.com/authorize',session_binding:'binding'}})
    if(u.pathname.endsWith('/scoped/connect/inspect'))return r.fulfill({json:{channel_id:'garden',channel_title:'Garden'}})
    if(u.pathname.endsWith('/scoped/connect/redeem')){
      assert.equal(r.request().postDataJSON().confirm_channel_id,'garden')
      redeems++;connected=true
      return r.fulfill({json:{connected:true,channel_id:'garden'}})
    }
    if(u.pathname.endsWith('/scoped/disconnect')){removals++;connected=false;return r.fulfill({json:{disconnected:true}})}
    if(u.pathname.endsWith('/playlists'))return r.fulfill({json:{items:[{playlist_id:'PLlist',title:'Favourites'}]}})
    if(u.pathname.endsWith('/search'))searches++
    return r.fulfill({json:{items:[{playlist_item_id:'p1',video_id:'abcdefghijk',title:'Garden talk',available:true}]}})
  })
  await page.route('https://www.youtube.com/**',r=>r.fulfill({contentType:'text/html',body:'Offline player'}))
  await id('shows-YouTube').click()
  await id('video-connect').click()
  await id('video-return').fill('https://choir.news/shows?youtube_connect=opaque')
  await id('video-inspect').click()
  await id('video-confirm').filter({hasText:'Garden'}).waitFor()
  assert.equal(redeems,0)
  await id('video-confirm').click()
  await id('video-disconnect').waitFor()
  assert.equal(redeems,1)
  await id('video-query').fill('garden')
  assert.equal(searches,0)
  await id('video-go').click()
  await page.waitForFunction(()=>document.querySelector('[data-testid=video-row-0]')?.innerText.includes('Garden talk'))
  await id('video-row-0').click()
  await id('video-slot').locator('iframe').waitFor()
  assert.equal(searches,1)
  await id('video-back').click()
  await id('shows-Playlists').click()
  await id('video-row-0').filter({hasText:'Favourites'}).click()
  await id('video-list-back').waitFor()
  await id('shows-YouTube').click()
  await id('video-disconnect').click()
  await id('video-cancel').click()
  assert.equal(removals,0)
  await id('video-disconnect').click()
  await id('video-remove').click()
  await id('video-connect').waitFor()
  assert.equal(removals,1)
  await id('shows-Podcasts').click()
  await page.unroute(yt)
  await page.unroute('https://www.youtube.com/**')
  await id('show-0').click()
  await id('bar-mark').click()
  await id('launcher-dock').getByRole('button',{name:'Shows',exact:true}).click()
  await id('show-description').filter({hasText:'Voices from home'}).waitFor()
  await id('follow-show').click()
  await id('show-episode-0').click()
  await id('episode-notes').filter({hasText:'Notes from the studio'}).waitFor()
  await id('find-transcript').fill('garden')
  await id('transcript-line').filter({hasText:'Garden notes'}).waitFor()
  assert.equal(await id('transcript-line').count(),1)
  await id('queue-episode').click()
  assert.equal(requests,0)
  await id('episode-back').click()
  await id('show-episode-1').click()
  await id('episode-unavailable').waitFor()
  await page.reload()
  await id('followed-0').click()
  assert.equal(await id('follow-show').innerText(),'Unfollow')
  await id('show-episode-0').click()
  await id('play-episode').click()
  await id('episode-error').waitFor()
  assert.ok(requests>0)
  await page.unroute(media)
  // Twenty seconds of silent PCM. Honor byte ranges so Chromium can seek.
  const wav=Buffer.alloc(44+320000)
  wav.write('RIFF');wav.writeUInt32LE(wav.length-8,4);wav.write('WAVEfmt ',8)
  wav.writeUInt32LE(16,16);wav.writeUInt16LE(1,20);wav.writeUInt16LE(1,22)
  wav.writeUInt32LE(8000,24);wav.writeUInt32LE(16000,28)
  wav.writeUInt16LE(2,32);wav.writeUInt16LE(16,34)
  wav.write('data',36);wav.writeUInt32LE(wav.length-44,40)
  const ranges=[]
  await page.route(media,r=>{
    const range=r.request().headers().range
    ranges.push(range??'full')
    const headers={'access-control-expose-headers':'Content-Range','accept-ranges':'bytes','access-control-allow-origin':'*'}
    const parts=range?.match(/^bytes=(\d*)-(\d*)$/)
    if(!parts)return r.fulfill({status:200,headers,contentType:'audio/wav',body:wav})
    const start=parts[1]?Number(parts[1]):Math.max(0,wav.length-Number(parts[2]))
    const end=parts[1]&&parts[2]?Math.min(wav.length-1,Number(parts[2])):wav.length-1
    if(start>end)return r.fulfill({status:416,headers:{...headers,'content-range':'bytes */'+wav.length}})
    return r.fulfill({status:206,headers:{...headers,'content-range':`bytes ${start}-${end}/${wav.length}`},contentType:'audio/wav',body:wav.subarray(start,end+1)})
  })
  const [partial,invalid]=await page.evaluate(async url=>{
    const inspect=async range=>{
      const r=await fetch(url,{headers:{Range:range},credentials:'omit'})
      return [r.status,r.headers.get('content-range'),(await r.arrayBuffer()).byteLength]
    }
    return [await inspect('bytes=10-19'),await inspect('bytes=500000-')]
  },media)
  assert.deepEqual(partial,[206,'bytes 10-19/'+wav.length,10])
  assert.deepEqual(invalid,[416,'bytes */'+wav.length,0])
  await id('play-episode').click()
  await page.waitForFunction(()=>{
    const a=document.querySelector('audio')
    return a&&!a.paused&&a.currentTime>0.2&&a.duration===20&&a.seekable.length&&a.seekable.end(0)>=9
  },null,{timeout:8000})
  await id('transcript-line').filter({hasText:'Garden notes'}).click()
  await page.waitForFunction(()=>document.querySelector('audio')?.currentTime>=7,null,{timeout:2500})
  const seek=await page.evaluate(async()=>{
    const a=document.querySelector('audio')
    const done=new Promise((resolve,reject)=>{
      const timer=setTimeout(()=>reject(Error('seek did not complete, readyState '+a.readyState)),8000)
      a.addEventListener('seeked',()=>{clearTimeout(timer);resolve(a.currentTime)},{once:true})
    })
    a.currentTime=8
    return done
  })
  assert.ok(seek>=8&&seek<9)
  await page.waitForFunction(()=>document.querySelector('audio')?.currentTime>8.4,null,{timeout:8000})
  const saved=await page.evaluate(()=>document.querySelector('audio').currentTime)
  console.log('episode seek',seek,ranges)
  await page.reload()
  await id('followed-0').click()
  await id('show-episode-0').click()
  assert.equal(await id('play-episode').innerText(),'Resume')
  await id('play-episode').click()
  await page.waitForFunction(position=>{
    const a=document.querySelector('audio')
    return a&&!a.paused&&a.currentTime>=Math.floor(position)&&a.currentTime<position+1
  },saved,{timeout:6000})
  await page.evaluate(()=>{document.querySelector('audio').currentTime=19.85})
  await id('bar-status').filter({hasText:'Finished'}).waitFor()
  await id('transcript-line').filter({hasText:'Garden notes'}).click()
  await page.waitForFunction(()=>{
    const a=document.querySelector('audio')
    return a&&!a.paused&&a.currentTime>=7&&a.currentTime<10
  })
  await id('bar-mark').click()
  await id('launcher-search').fill('Autoradio')
  await id('launcher-hit').filter({hasText:'Autoradio'}).first().click()
  await page.waitForURL(url=>url.pathname===new URL(base).pathname)
  await page.reload()
  await id('radio-page').waitFor()
  console.log('ok episode audio advances, reload stays silent, Resume seeks to saved position')
  console.log('ok Shows opens inside Exact, follows, restores, queues without playing and surfaces missing media')
 }finally{
  await page.unroute(session,signed)
  for(const pattern of [popular,feed,media,captions])await page.unroute(pattern)
 }
}
