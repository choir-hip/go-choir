// A native HTML input cannot hold a Contract child. Use the same ground
// geometry and brush tiles as PaintedField for its background and those of
// dynamically mounted controls. Never insert children into an Exact node.
import {fieldBrush,groundPaint,groundTones,rgb01ToHex} from '../AutoradioLab/rothko-field.ts'
import {brushPaint} from '../AutoradioLab/rothko-brush.ts'
import {rgb} from '../AutoradioLab/theme-color.ts'

function mixHex(a:string,b:string,weightA:number):string{
  const ca=rgb(a),cb=rgb(b)
  if(!ca||!cb)return a
  const w=Math.max(0,Math.min(1,weightA)),v=1-w
  return rgb01ToHex({r:(ca[0]*w+cb[0]*v)/255,g:(ca[1]*w+cb[1]*v)/255,b:(ca[2]*w+cb[2]*v)/255})
}

// Exact keeps audible programmes running in hidden pages and supplies
// metadata. WebKit's audio category and system transport are separate.
// Keep the transport while paused so an interruption can be resumed.
if (typeof document !== 'undefined') {
  let retire: (() => void) | undefined
  let current: HTMLAudioElement | undefined
  const titles = new WeakMap<HTMLAudioElement, MediaMetadata>()
  document.addEventListener('choir-preview-playing',()=>{
    if (!current) return
    const media = navigator.mediaSession
    if (media?.metadata) {
      titles.set(current,media.metadata)
      media.metadata = null
    }
    retire?.()
  })
  // Queued notifications can describe a command since superseded. The
  // natural end also queues pause before ended. Let ended alone advance.
  for (const name of ['play','pause']) window.addEventListener(name,event=>{
    const audio=event.target
    if (!(audio instanceof HTMLAudioElement) || audio.id !== 'radio-audio') return
    if (name === 'play' ? audio.paused : !audio.paused || audio.ended) event.stopImmediatePropagation()
  },true)
  document.addEventListener('play', event => {
    const audio = event.target
    if (!(audio instanceof HTMLMediaElement) || audio.paused || audio.muted || !audio.volume || audio === current) return
    if (!(audio instanceof HTMLAudioElement) || audio.id !== 'radio-audio') {
      retire?.()
      return
    }
    retire?.()
    current = audio
    const media = navigator.mediaSession
    // The paused element can outlive a Files or Mail preview. Exact
    // deduplicates unchanged metadata on that same element.
    if (media && !media.metadata && titles.has(audio)) media.metadata = titles.get(audio)!
    const listeners = new AbortController()
    const options = {signal:listeners.signal}
    let claimed = false
    const state = () => {
      if (audio !== current) return
      const playing = !listeners.signal.aborted && !audio.paused && !audio.ended
      try {
        const session = (navigator as Navigator & {audioSession?: {type:string}}).audioSession
        if (playing && session?.type === 'auto') {
          session.type = 'playback'
          claimed = true
        } else if (!playing && claimed) {
          if (session?.type === 'playback') session.type = 'auto'
          claimed = false
        }
      } catch { /* Category support is optional. */ }
      if (media) media.playbackState = playing ? 'playing' : 'paused'
    }
    function action(name:'play'|'pause', fn:(()=>void)|null) {
      try { media?.setActionHandler(name,fn) } catch { /* Unsupported transport. */ }
    }
    action('pause',()=>{if (audio.isConnected && audio === current) audio.pause()})
    action('play',()=>{
      if (audio.isConnected && audio === current && audio.paused && !audio.ended)
        void audio.play().catch(state)
    })
    const release = () => {
      if (current !== audio) return
      listeners.abort()
      state()
      action('play',null)
      action('pause',null)
      if (media) media.playbackState = 'none'
      current = undefined
      retire = undefined
    }
    retire = release
    for (const name of ['pause','play']) audio.addEventListener(name,state,options)
    for (const name of ['ended','emptied','error']) audio.addEventListener(name,release,options)
    state()
  },true)
}

// Exact 2 groups actions on a shared Ground. Only independent surfaces
// without a Contract PaintedField need their own host drawing.
// A selectable row is one field, including any accessory controls.
const lists=['item-','latest-episode-','show-','subscription-','followed-','transcript-line','skill-','notebook-line-','switch-member-','launcher-hit','theme-','voice-','computer-','chapter-']
// Settings uses ordinary projected grounds. Keep the shared contour's
// undercoat and halo distinct even when two rows have identical paper.
const settingsRow='[data-testid="settings-page"] button:is([data-testid="account-open"],[data-testid="settings-appearance"],[data-testid^="voice-"],[data-testid^="theme-"],[data-testid^="mode-"],[data-testid^="switch-member-"],[data-testid="account-login"],[data-testid="registration-mail"],[data-testid="recover-mail"],[data-testid="account-logout"],[data-testid="account-delete"])'
const rowSelector=settingsRow+','+lists.map(name=>'button[data-testid^="'+name+'"]:not([aria-label="Previous revision"]):not([data-testid="computer-refresh"])').join(',')+',button[data-testid^="package-"]:not([data-testid="package-confirm"])'
const queueSelector='[data-testid^="radio-next-"]:has(>button[data-testid^="radio-next-play-"]),[data-testid^="radio-heard-"]:has(>button)'
const landingControlSelector='button[data-testid="landing-autoradio-play"],button[data-testid="landing-open-autoradio"],button[data-testid="landing-submit"],button[data-testid^="landing-chip-"],button[data-testid="landing-back"],button[data-testid="landing-open-desktop"],button[data-testid="landing-signin-desktop"],[data-testid="landing-embedded-app"],[data-testid="app-viewport"]'
const selector='[data-testid^="shelf-entry-"],'+queueSelector+','+rowSelector+','+landingControlSelector+','+'[data-testid="file-actions"],[data-testid="mail-fields"],input:not([data-testid="mail-to"]):not([data-testid="mail-subject"]):not([data-testid="ask-draft"]):not([data-testid="launcher-search"]):not([data-testid="landing-prompt"]),textarea:not([data-testid="texture-source"]):not([data-testid="ask-draft"]),[data-testid^="frame-"],[data-testid="ask-panel"],[data-testid="radio-cannot"]'
// Keep the whole projection inside the column. Only paint extends past
// the row vertically. Veil contours carry the same ink from edge to core.
function listField(seed:string,w:number,h:number,gap:number){
  const {reach}=fieldBrush(w,h)
  const room=Math.ceil(reach)
  const ground=groundPaint(seed+'|'+w+'x'+h+'~'+room+'x'+room)
  return {ground,feather:reach/2,outset:(ground.bleed+room+gap/2)+'px '+room+'px'}
}
// Inert content is absent from browser hit testing. Keep the first-click
// shield and scroll real panes, so Exact still receives their scroll events.
// Listeners live only on visible desktop shields, never on the document.
const wiredShields=new WeakSet<HTMLElement>()
function scrollBehind(shield:HTMLElement){
  if(wiredShields.has(shield))return
  wiredShields.add(shield)
  function visibleAt(pane:HTMLElement,frame:HTMLElement,x:number,y:number){
    for(let el:HTMLElement|null=pane;el&&el!==frame;el=el.parentElement){
      const style=getComputedStyle(el)
      if(style.visibility==='hidden'||style.opacity==='0'||style.display==='none')return false
      if(el!==pane&&style.overflow==='visible')continue
      const rect=el.getBoundingClientRect()
      if((el===pane||style.overflowX!=='visible')&&(x<rect.left||x>=rect.right))return false
      if((el===pane||style.overflowY!=='visible')&&(y<rect.top||y>=rect.bottom))return false
    }
    return true
  }
  function move(x:number,y:number,dx:number,dy:number,mode:number){
    const frame=shield.parentElement
    if(!frame||shield.closest('[inert]'))return false
    // Exact emits overflow on scroll containers. Try nested panes first,
    // then their parent when a pane has reached the end of its range.
    const vertical=Math.abs(dy)>=Math.abs(dx)
    const panes=frame.querySelectorAll<HTMLElement>('[style*="overflow-y:"],[style*="overflow-x:"],[style*="overflow:"],textarea')
    for(let i=panes.length-1;i>=0;i--){
      const pane=panes[i]
      const axis=vertical?pane.style.overflowY:pane.style.overflowX
      if(axis!=='auto'&&axis!=='scroll'&&pane.tagName!=='TEXTAREA')continue
      if(!visibleAt(pane,frame,x,y))continue
      const style=getComputedStyle(pane)
      if(!['auto','scroll'].includes(vertical?style.overflowY:style.overflowX))continue
      const scale=mode===1?(parseFloat(style.lineHeight)||16):mode===2?(vertical?pane.clientHeight:pane.clientWidth):1
      const before=vertical?pane.scrollTop:pane.scrollLeft
      pane.scrollBy({top:vertical?dy*scale:0,left:vertical?0:dx*scale,behavior:'instant'})
      if((vertical?pane.scrollTop:pane.scrollLeft)!==before)return true
    }
    return false
  }
  shield.addEventListener('wheel',event=>{
    if(event.ctrlKey||event.metaKey||event.defaultPrevented)return
    if(move(event.clientX,event.clientY,event.deltaX,event.deltaY,event.deltaMode))event.preventDefault()
  },{passive:false})
  if(!shield.dataset.testid?.startsWith('raise-'))return
  let finger:Touch|undefined
  shield.addEventListener('touchstart',event=>{
    finger=event.touches.length===1?event.touches[0]:undefined
  },{passive:true})
  shield.addEventListener('touchmove',event=>{
    const prior=finger
    finger=event.touches.length===1?event.touches[0]:undefined
    if(!prior||!finger||prior.identifier!==finger.identifier)return
    if(move(prior.clientX,prior.clientY,prior.clientX-finger.clientX,prior.clientY-finger.clientY,0))event.preventDefault()
  },{passive:false})
}

let dispose:undefined|(()=>void)
export function paintControls(id:string,paper:string,paper2:string,inks:string,reduced:boolean){
  dispose?.()
  dispose=undefined
  const [fg,muted,accent,accent2,onAccent,success,danger]=inks.split(';')
  const theme={id,paper,paper2,fg,muted,accent,accent2,onAccent,success,danger,fieldMode:'color-field'}
  const tones=groundTones(theme)
  const masks=(window as any).choirWeb?.masks
  // Exact owns the style attribute and replaces it on projection.
  const stylesheet=document.createElement('style')
  // Install geometry before the first measurement. Wrapping text inside
  // ResizeObserver changes row height during its own delivery.
  stylesheet.textContent=`
    :is(${rowSelector}){box-sizing:border-box!important;padding-inline:14px!important;margin-block:0!important}
    :is(${rowSelector}):not([data-testid^="chapter-"],[data-testid^="mode-"]){text-align:left!important}
    ${settingsRow}[data-testid^="mode-"]{padding-inline:3px!important}
    ${settingsRow}{padding-block:8px!important}
    [data-testid="account-field"]>:has(>[data-testid="account-address"],>[data-testid="registration-mail"],>[data-testid="recover-mail"]){display:contents!important}
    [data-testid="account-field"]>:not(button,input){margin-block:6px}
    [data-testid="landing-embedded-app"]>[data-testid="app-main"]{
      -webkit-mask-image:linear-gradient(to right,transparent,#000 14px,#000 calc(100% - 14px),transparent),linear-gradient(to bottom,transparent,#000 14px,#000 calc(100% - 14px),transparent);
      -webkit-mask-composite:source-in;
      mask-image:linear-gradient(to right,transparent,#000 14px,#000 calc(100% - 14px),transparent),linear-gradient(to bottom,transparent,#000 14px,#000 calc(100% - 14px),transparent);
      mask-composite:intersect;
    }
    [data-testid="landing-embedded-app"]>[data-testid="bottom-overlay"]{
      -webkit-mask-image:linear-gradient(to right,transparent,#000 14px,#000 calc(100% - 14px),transparent),linear-gradient(to bottom,#000 calc(100% - 10px),transparent);
      -webkit-mask-composite:source-in;
      mask-image:linear-gradient(to right,transparent,#000 14px,#000 calc(100% - 14px),transparent),linear-gradient(to bottom,#000 calc(100% - 10px),transparent);
      mask-composite:intersect;
    }
    [data-testid="landing-edition"] img{
      -webkit-mask-image:linear-gradient(to right,transparent,#000 10px,#000 calc(100% - 10px),transparent),linear-gradient(to bottom,transparent,#000 10px,#000 calc(100% - 10px),transparent);
      -webkit-mask-composite:source-in;
      mask-image:linear-gradient(to right,transparent,#000 10px,#000 calc(100% - 10px),transparent),linear-gradient(to bottom,transparent,#000 10px,#000 calc(100% - 10px),transparent);
      mask-composite:intersect;
    }
  `
  document.head.append(stylesheet)
  type RuleEntry={id:number,rule:CSSStyleRule,refs:number}
  const cache=new Map<string,RuleEntry>()
  let serial=0
  const known=new Map<HTMLElement,string>()
  const dropRules=(dead:Set<CSSStyleRule>)=>{
    if(!dead.size)return
    const sheet=stylesheet.sheet
    if(!sheet)return
    for(let i=sheet.cssRules.length-1;i>=0;i--){
      const r=sheet.cssRules[i] as CSSStyleRule
      if(dead.has(r)){
        sheet.deleteRule(i)
        dead.delete(r)
        if(!dead.size)break
      }
    }
  }
  const releaseKey=(key:string,dead?:Set<CSSStyleRule>)=>{
    if(!key)return
    const entry=cache.get(key)
    if(!entry)return
    entry.refs--
    if(entry.refs<=0){
      cache.delete(key)
      if(dead)dead.add(entry.rule)
      else dropRules(new Set([entry.rule]))
    }
  }
  const paint=(el:HTMLElement,width:number,height:number)=>{
    const tag=el.dataset.testid||el.tagName
    const frame=tag.startsWith('frame-')
    const prevKey=known.get(el)||''
    if(width<2||height<2||tag==='app-viewport'||(frame&&!el.querySelector('[data-testid^="move-"]'))){
      el.removeAttribute('data-rothko')
      known.set(el,'')
      releaseKey(prevKey)
      return
    }
    const w=Math.ceil(width/4)*4,h=Math.ceil(height/4)*4
    const queue=el.matches(queueSelector)
    // Reuse a small set of contours across the virtual list.
    const row=el.matches(rowSelector)
    const list=queue||(row&&!el.matches(settingsRow))||tag.startsWith('shelf-entry-')
    const seed=list?tag.replace(/\d+$/,n=>String(Number(n)%7)):tag.replace(/-\d+$/, '')
    const isSample=tag.startsWith('theme-')
    const sample=isSample?getComputedStyle(el):null
    const swatch=(key:string,fallback:string)=>sample?.getPropertyValue('--sample-'+key).trim()||fallback
    const sampleInks=swatch('inks',inks).replaceAll('|',';')
    const [face,quiet,primary,secondary,onPrimary,positive,negative]=sampleInks.split(';')
    const palette=sample?{...theme,id:tag.slice(6),paper:swatch('paper',paper),paper2:swatch('paper2',paper2),fg:face,muted:quiet,accent:primary,accent2:secondary,onAccent:onPrimary,success:positive,danger:negative}:theme
    const gap=list&&el.parentElement?parseFloat(getComputedStyle(el.parentElement).rowGap)||0:0
    const landingAccent=tag==='landing-submit'||tag==='landing-signin-desktop'||(tag==='landing-autoradio-play'&&el.getAttribute('aria-pressed')!=='true')||(tag.startsWith('landing-chip-')&&el.getAttribute('aria-pressed')==='true')
    const landingSubtle=tag==='landing-open-autoradio'
    const landingMat=tag==='landing-embedded-app'
    const landingBtn=landingAccent||landingSubtle||tag==='landing-autoradio-play'||tag.startsWith('landing-chip-')||tag==='landing-back'||tag==='landing-open-desktop'
    const card=row||tag.startsWith('shelf-entry-')||queue||landingBtn||landingMat||el.matches('[data-testid=mail-fields],input,textarea:not([data-testid="texture-source"]):not([data-testid="ask-draft"]),[data-testid=radio-cannot]')
    const tone=landingAccent?'accent':landingSubtle?'subtle':landingMat?'mat':landingBtn?'lfield':(card?'card':'frame')
    const key=(list?'1':'0')+'|'+tone+'|'+(isSample?'1':'0')+'|'+gap+'|'+seed+'|'+w+'x'+h+'|'+palette.paper+'|'+palette.paper2+'|'+sampleInks
    const existing=cache.get(key)
    if(prevKey===key&&existing){
      if(el.getAttribute('data-rothko')!==String(existing.id))el.setAttribute('data-rothko',String(existing.id))
      return
    }
    let entry=existing
    if(!entry){
      const tint=sample?groundTones(palette):tones
      const field=list?listField(seed,w,h,gap):null
      const g=field?.ground??groundPaint(seed+'|'+w+'x'+h)
      const body=landingAccent?palette.accent:landingSubtle?mixHex(palette.paper,palette.paper2,0.55):card?palette.paper2:paper
      const under=landingAccent?mixHex(palette.accent,palette.paper,0.6):(card?(g.warm?tint.glowWarm:tint.glow):(g.warm?tones.deepWarm:tones.deep))
      const halo=landingAccent?palette.accent:(tint.halo||body)
      const softBlur=landingBtn?1.35:landingMat?2.2:0
      const pad=softBlur?Math.ceil(softBlur*3):0
      const vb=pad?(-pad)+' '+(-pad)+' '+(g.fullWidth+2*pad)+' '+(g.fullHeight+2*pad):'0 0 '+g.fullWidth+' '+g.fullHeight
      let svg='<svg xmlns="http://www.w3.org/2000/svg" viewBox="'+vb+'" preserveAspectRatio="none">'
      // Tint the entire stack once. A darker undercoat on just the outer
      // paths would draw a rim on top of the adjoining field.
      if(field){
        svg+='<filter id="feather"><feGaussianBlur stdDeviation="'+field.feather+'"/></filter>'
        svg+='<g filter="url(#feather)" opacity="'+(sample?1:0.84)+'">'
      }else if(softBlur){
        svg+='<defs><filter id="soft" x="-25%" y="-25%" width="150%" height="150%"><feGaussianBlur stdDeviation="'+softBlur+'"/></filter></defs>'
        svg+='<g filter="url(#soft)">'
      }
      for(const c of g.coats){
        const color=list?body:c.role==='body'?body:c.role==='halo'?halo:under
        svg+='<path fill="'+color+'" opacity="'+c.opacity+'" d="'+c.d+'"/>'
      }
      if(list&&!sample){
        const face=g.coats.at(-1)!
        svg+='<path fill="'+under+'" opacity="0.32" d="'+face.d+'"/>'
      }
      if(masks&&!reduced&&g.hasTiles&&tint.brushed){
        const colors=brushPaint(body+'|'+under+'|'+(landingAccent?palette.onAccent:''),palette).coats
        if(colors.length>=3){
          const solid=g.coats.filter(c=>c.opacity===1).at(-1)!
          svg+='<clipPath id="edge"><path d="'+solid.d+'"/></clipPath><g clip-path="url(#edge)">'
          for(const t of g.tiles){
            const bounds='x="'+(t.x+g.bleed)+'" y="'+(t.y+g.bleed)+'" width="'+t.w+'" height="'+t.h+'"'
            svg+='<mask id="m'+t.id+'" mask-type="alpha"><image '+bounds+' preserveAspectRatio="none" href="data:image/png;base64,'+masks[t.id]+'"/></mask><rect '+bounds+' fill="'+colors[t.id].tint+'" mask="url(#m'+t.id+')"/>'
          }
          svg+='</g>'
        }
      }
      if(list||softBlur)svg+='</g>'
      const sheet=stylesheet.sheet!
      const ruleId=++serial
      const slot=sheet.insertRule('[data-rothko="'+ruleId+'"]{}',sheet.cssRules.length)
      const rule=sheet.cssRules[slot] as CSSStyleRule
      rule.style.setProperty('--control-outset',field?.outset??(g.bleed+pad)+'px')
      rule.style.setProperty('--control-image','url("data:image/svg+xml,'+encodeURIComponent(svg+'</svg>')+'")')
      entry={id:ruleId,rule,refs:0}
      cache.set(key,entry)
    }
    entry.refs++
    el.setAttribute('data-rothko',String(entry.id))
    known.set(el,key)
    releaseKey(prevKey)
  }
  const sizes=new ResizeObserver(entries=>{
    for(const entry of entries){
      const el=entry.target as HTMLElement
      if(!el.isConnected)continue
      const size=entry.borderBoxSize?.[0]
      paint(el,size?.inlineSize??el.offsetWidth,size?.blockSize??el.offsetHeight)
    }
  })
  const paletteChanges=new MutationObserver(changes=>{
    for(const el of new Set(changes.map(c=>c.target as HTMLElement))){
      if(el.isConnected&&known.has(el))paint(el,el.offsetWidth,el.offsetHeight)
    }
  })
  const watch=(el:HTMLElement)=>{
    if(el.dataset.testid==='page-field'||el.parentElement?.dataset.testid==='theme-root')return
    if(!known.has(el)){
      known.set(el,'')
      const tid=el.dataset.testid||''
      if(tid.startsWith('theme-'))paletteChanges.observe(el,{attributes:true,attributeFilter:['style']})
      else if(tid==='app-viewport'||tid==='landing-embedded-app'||tid==='landing-autoradio-play'||tid.startsWith('landing-chip-'))paletteChanges.observe(el,{attributes:true,attributeFilter:['aria-pressed','data-testid']})
      sizes.observe(el,{box:'border-box'})
    }
  }
  const shields='button[data-testid^="raise-"],button[data-testid^="lift-"],[data-testid="window-title"]'
  const targets=shields+','+selector
  const register=(el:HTMLElement)=>{
    if(el.matches(shields))scrollBehind(el)
    else watch(el)
  }
  const discover=(node:HTMLElement)=>{
    if(node.matches(targets))register(node)
    if(node.childElementCount)node.querySelectorAll<HTMLElement>(targets).forEach(register)
  }
  const observer=new MutationObserver(records=>{
    let removed=false
    for(const record of records){
      for(const node of record.addedNodes)if(node instanceof HTMLElement)discover(node)
      // A clock or label text replacement cannot detach a control.
      if(!removed)for(const node of record.removedNodes)if(node.nodeType===Node.ELEMENT_NODE){removed=true;break}
    }
    if(removed){
      const dead=new Set<CSSStyleRule>()
      for(const [el,prevKey] of known){
        if(!el.isConnected){
          sizes.unobserve(el)
          known.delete(el)
          releaseKey(prevKey,dead)
        }
      }
      dropRules(dead)
    }
  })
  observer.observe(document.documentElement,{childList:true,subtree:true})
  discover(document.documentElement)
  dispose=()=>{
    observer.disconnect()
    paletteChanges.disconnect();sizes.disconnect()
    stylesheet.remove()
    for(const el of known.keys())el.removeAttribute('data-rothko')
    known.clear()
    cache.clear()
  }
}

// Exact has no embedded video provider control. Limit the iframe to the
// selected video in the Autoradio queue. Leave navigation to Exact.
let stopPlayer:(()=>void)|undefined
let player:{key:string, control:(play:boolean)=>void}|undefined
// Keep one position only for remounting this play, never for another
// selection or replay. No video data is written to device storage.
let resume={key:'',second:0}
export function mountVideo(src:string,playing:boolean,sequence:number,visible:boolean){
  const key=src+'|'+sequence
  if(resume.key!==key)resume={key,second:0}
  if(visible&&player?.key===key){player.control(playing);return}
  stopPlayer?.()
  if(!src||!visible)return
  let frame:HTMLIFrameElement|undefined
  const origin='https://www.youtube.com'
  const send=(event:string,func='',args:string[]=[])=>frame?.contentWindow?.postMessage(JSON.stringify({event,func,args}),origin)
  let desired=playing
  const control=(play:boolean)=>{
    desired=play
    send('command',play?'playVideo':'pauseVideo')
  }
  player={key,control}
  const receive=(event:MessageEvent)=>{
    if(event.origin!==origin||!frame?.isConnected||event.source!==frame.contentWindow)return
    let payload
    try{payload=JSON.parse(event.data)}catch{return}
    if(payload?.event==='infoDelivery'&&Number.isFinite(payload.info?.currentTime)&&payload.info.currentTime>=0){
      resume.second=Math.floor(payload.info.currentTime)
      return
    }
    if(payload?.event==='onReady'){control(desired);return}
    if(payload?.event!=='onStateChange')return
    const action=payload.info===0?'ended':payload.info===1?'started':payload.info===2?'paused':''
    if(action)document.querySelector<HTMLButtonElement>('[data-testid="youtube-'+action+'"]')?.click()
  }
  window.addEventListener('message',receive)
  const attach=()=>{
    const slot=document.querySelector<HTMLElement>('[data-testid="video-slot"]')
    if(!slot||frame)return
    frame=document.createElement('iframe')
    frame.title='YouTube player'
    frame.allow='autoplay; encrypted-media; picture-in-picture; fullscreen'
    frame.referrerPolicy='strict-origin-when-cross-origin'
    frame.style.cssText='border:0;width:100%;height:100%;display:block'
    frame.onload=()=>{
      send('listening')
      send('command','addEventListener',['onStateChange'])
      send('command','addEventListener',['onReady'])
      control(desired)
    }
    const link=new URL(src)
    if(resume.second>0)link.searchParams.set('start',String(resume.second))
    link.searchParams.set('origin',location.origin)
    link.searchParams.set('autoplay',desired?'1':'0')
    frame.src=link.href
    ;(slot.shadowRoot??slot.attachShadow({mode:'open'})).replaceChildren(frame)
    const radio=slot.closest<HTMLElement>('[data-testid="radio-page"]')
    if(radio)radio.scrollTop=0
    observer.disconnect()
  }
  const observer=new MutationObserver(attach)
  observer.observe(document.documentElement,{childList:true,subtree:true})
  stopPlayer=()=>{
    window.removeEventListener('message',receive)
    observer.disconnect()
    frame?.remove()
    player=undefined
    stopPlayer=undefined
  }
  attach()
}

// Tab storage and the navigation type are Web-only. Consume the hint once,
// including on a normal navigation, so bookmarks always take precedence.
const desktopKey='choir.exact3.desktop.v1'
export function takeDesktop():string{
  try{
    const raw=sessionStorage.getItem(desktopKey)
    sessionStorage.removeItem(desktopKey)
    const nav=performance.getEntriesByType('navigation')[0] as PerformanceNavigationTiming|undefined
    return nav?.type==='reload' ? raw??'' : ''
  }catch{return ''}
}
export function storeDesktop(raw:string):void{
  try{
    if(raw)sessionStorage.setItem(desktopKey,raw)
    else sessionStorage.removeItem(desktopKey)
  }catch{try{sessionStorage.removeItem(desktopKey)}catch{}}
}
