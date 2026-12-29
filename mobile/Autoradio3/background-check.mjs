// Exercise the Exact visibility handler mid-programme. This does not
// simulate iOS process suspension or another app taking audio focus.
import assert from 'node:assert/strict'

export async function installSessionProbe(page){
  await page.evaluate(()=>{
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
