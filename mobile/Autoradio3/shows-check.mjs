// Exercise the real launcher, feed parser and shared queue with intercepted
// publishers. Opening a show must never request an enclosure by itself.
import assert from 'node:assert/strict'
export async function showsCheck(page,base){
 const id=name=>page.getByTestId(name)
 const feed='https://publisher.example/rss'
 const popular='**/api/platform/podcast-popular**'
 const media='https://publisher.example/test.mp3'
 let requests=0
 await page.route(popular,r=>r.fulfill({json:{feeds:[{feed_url:feed,title:'Public radio'}]}}))
 await page.route(feed,r=>r.fulfill({contentType:'application/rss+xml',body:'<rss><channel><title>Public radio</title><item><title>Episode one</title><guid>one</guid><enclosure url="'+media+'" type="audio/mpeg"/></item><item><title>Unavailable</title></item></channel></rss>'}))
 await page.route(media,r=>{requests++;return r.abort()})
 try{
  await page.setViewportSize({width:1440,height:900})
  await page.goto(base)
  const launch=async tile=>{
    await id('bar-mark').click()
    await id('menu-'+tile).click()
  }
  await launch('podcasts')
  await id('show-0').click()
  await id('show-episode-0').waitFor()
  await launch('paper')
  await id('frame-paper').waitFor()
  await launch('podcasts')
  await id('show-episode-0').waitFor()
  assert.equal(await id('frame-shows').count(),1)
  await id('close-shows').click()
  await id('frame-shows').waitFor({state:'detached'})
  await id('adjust-paper').waitFor()
  assert.equal(new URL(page.url()).pathname,new URL(base+'paper').pathname)
  await id('close-paper').click()
  await id('frame-paper').waitFor({state:'detached'})
  assert.equal(await id('frame-shows').count(),0)
  await page.setViewportSize({width:390,height:844})
  await page.goto(base)
  await id('bar-mark').click()
  await id('menu-podcasts').click()
  await id('show-0').click()
  await id('follow-show').click()
  await id('show-episode-0').click()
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
  await page.route(media,r=>{
    const start=Number(r.request().headers().range?.match(/bytes=(\d+)/)?.[1]??0)
    return r.fulfill({status:206,headers:{'accept-ranges':'bytes','content-range':`bytes ${start}-${wav.length-1}/${wav.length}`,'access-control-allow-origin':'*'},contentType:'audio/wav',body:wav.subarray(start)})
  })
  await id('play-episode').click()
  await page.waitForFunction(()=>document.querySelector('audio')?.currentTime>0.2)
  await page.evaluate(()=>document.querySelector('audio').currentTime=8)
  await page.waitForFunction(()=>document.querySelector('audio').currentTime>8.4)
  await page.reload()
  await id('followed-0').click()
  await id('show-episode-0').click()
  assert.equal(await id('play-episode').innerText(),'Resume')
  await id('play-episode').click()
  await page.waitForFunction(()=>document.querySelector('audio')?.currentTime>=8)
  console.log('ok episode audio advances, reload stays silent, Resume seeks to saved position')
  console.log('ok Shows opens inside Exact, follows, restores, queues without playing and surfaces missing media')
 }finally{
  for(const pattern of [popular,feed,media])await page.unroute(pattern)
 }
}
