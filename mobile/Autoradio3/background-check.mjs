// Exercise the Exact visibility handler mid-programme. This does not
// simulate iOS process suspension or another app taking audio focus.
import assert from 'node:assert/strict'

export async function installSessionProbe(page){
  await page.evaluate(()=>{
    if(!window.transport){
      window.transport={}
      // WebKit can discard navigator's unreferenced MediaSession wrapper.
      const prototype=Object.getPrototypeOf(navigator.mediaSession)
      const set=prototype.setActionHandler
      prototype.setActionHandler=function(name,fn){
        set.call(this,name,fn)
        window.transport[name]=fn
      }
    }
    if(!navigator.audioSession)Object.defineProperty(navigator,'audioSession',{configurable:true,value:{type:'auto'}})
  })
}

export async function checkBackground(page,title,paused=false){
  const state=await page.getByTestId('radio-audio').evaluate(async audio=>{
    const before=audio.currentTime
    const src=audio.currentSrc
    try{
      for(const [key,value] of [['visibilityState','hidden'],['hidden',true]])
        Object.defineProperty(document,key,{configurable:true,value})
      document.dispatchEvent(new Event('visibilitychange'))
      await new Promise(resolve=>setTimeout(resolve,450))
      return {same:audio.isConnected&&audio.currentSrc===src,paused:audio.paused,
        advanced:audio.currentTime>before,session:navigator.audioSession.type,
        title:navigator.mediaSession?.metadata?.title}
    }finally{
      delete document.visibilityState
      delete document.hidden
      document.dispatchEvent(new Event('visibilitychange'))
    }
  })
  assert.deepEqual(state,{same:true,paused,advanced:!paused,session:paused?'auto':'playback',title})
  if(paused)assert.ok(await page.getByTestId('radio-audio').evaluate(a=>a.paused))
}

export async function checkTransport(page){
  try{
    await page.evaluate(()=>{
      Object.defineProperty(document,'visibilityState',{configurable:true,value:'hidden'})
      Object.defineProperty(document,'hidden',{configurable:true,value:true})
      document.dispatchEvent(new Event('visibilitychange'))
    })
    await interruptedPlayer(page)
  }finally{
    await page.evaluate(()=>{
      delete document.visibilityState
      delete document.hidden
      document.dispatchEvent(new Event('visibilitychange'))
    })
  }
}

async function interruptedPlayer(page){
  const player=await page.getByTestId('radio-audio').elementHandle()
  // An interruption can pause the element without sending a button action.
  const position=await player.evaluate(a=>{a.pause();return a.currentTime})
  await page.waitForFunction(()=>navigator.mediaSession.playbackState==='paused'
    &&document.querySelector('[data-testid=bar-play]')?.getAttribute('aria-label')==='Play the radio',null,{timeout:2500})
  const title=await page.evaluate(()=>navigator.mediaSession.metadata?.title)
  assert.ok(title)
  await player.evaluate(a=>a.dispatchEvent(new Event('play')))
  await page.waitForTimeout(100)
  assert.ok(await player.evaluate(a=>a.paused),'a stale play event resumed a paused programme')
  await page.evaluate(()=>window.transport.play())
  await page.waitForFunction(([a,t])=>a.isConnected&&!a.paused&&a.currentTime>t
    &&navigator.mediaSession.playbackState==='playing'
    &&document.querySelector('[data-testid=bar-play]')?.getAttribute('aria-label')==='Pause the radio',[player,position],{timeout:4000})
  await player.evaluate(a=>a.dispatchEvent(new Event('pause')))
  await page.waitForTimeout(100)
  assert.ok(await player.evaluate(a=>!a.paused),'a stale pause event stopped playback')
  await page.evaluate(()=>window.transport.pause())
  await page.waitForFunction(()=>navigator.mediaSession.playbackState==='paused',null,{timeout:2500})
  assert.ok(await player.evaluate(a=>a.paused))
  await page.evaluate(()=>window.transport.play())
  await page.waitForFunction(a=>!a.paused&&navigator.mediaSession.playbackState==='playing',player,{timeout:4000})
  await player.dispose()
}
