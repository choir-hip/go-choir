// The static Web projector has no transitionend action. Return the visit
// only after a transparent frame. Exact owns cancellation and fallback.
export async function paintedVisit(visit:number):Promise<number>{
  const frame=()=>new Promise<number>(resolve=>requestAnimationFrame(resolve))
  let lastProgress=await frame()
  let lastTime=-1
  const sheet=document.querySelector<HTMLElement>('[data-testid="appearance-menu"]')
  if(!sheet)return -1
  while(sheet.isConnected && sheet.hasAttribute('inert')){
    const opacity=getComputedStyle(sheet).opacity
    if(opacity==='0'){
      await frame()
      return visit
    }
    // Resolve a stalled or missing transition through shared cleanup.
    const exit=sheet.getAnimations().find(a=>a.playState==='running' && 'transitionProperty' in a && a.transitionProperty==='opacity')
    const duration=Number(exit?.effect?.getComputedTiming().endTime)
    if(!exit||!Number.isFinite(duration)||duration<=0)return -1
    const now=await frame()
    const time=Number(exit.currentTime)
    if(time>lastTime){lastProgress=now;lastTime=time}
    else if(now-lastProgress>=duration)return -1
  }
  return -1
}
