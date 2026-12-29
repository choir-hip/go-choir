// Exercise the Exact visibility handler mid-programme. This does not
// simulate iOS process suspension or another app taking audio focus.
import assert from 'node:assert/strict'

export async function installSessionProbe(page){
  await page.evaluate(()=>{
    if(!window.transport){
      window.transport={}
      const media=navigator.mediaSession
      const set=media.setActionHandler.bind(media)
      media.setActionHandler=(name,fn)=>{set(name,fn);window.transport[name]=fn}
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
  const player=await page.getByTestId('radio-audio').elementHandle()
  // An interruption can pause the element without sending a button action.
  const position=await player.evaluate(a=>{a.pause();return a.currentTime})
  await page.waitForFunction(()=>navigator.mediaSession.playbackState==='paused'
    &&document.querySelector('[data-testid=bar-play]')?.getAttribute('aria-label')==='Play the radio',null,{timeout:2500})
  await page.evaluate(()=>window.transport.play())
  await page.waitForFunction(([a,t])=>a.isConnected&&!a.paused&&a.currentTime>t
    &&navigator.mediaSession.playbackState==='playing'
    &&document.querySelector('[data-testid=bar-play]')?.getAttribute('aria-label')==='Pause the radio',[player,position],{timeout:4000})
  await page.evaluate(()=>window.transport.pause())
  await page.waitForFunction(()=>navigator.mediaSession.playbackState==='paused',null,{timeout:2500})
  assert.ok(await player.evaluate(a=>a.paused))
  await page.evaluate(()=>window.transport.play())
  await page.waitForFunction(a=>!a.paused&&navigator.mediaSession.playbackState==='playing',player,{timeout:4000})
  await player.dispose()
}
