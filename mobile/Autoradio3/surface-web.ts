// A native HTML input cannot hold a Contract child. Use the same ground
// geometry and brush tiles as PaintedField for its background and those of
// dynamically mounted controls. Never insert children into an Exact node.
import {groundPaint,groundTones} from '../AutoradioLab/rothko-field.ts'
import {brushPaint} from '../AutoradioLab/rothko-brush.ts'

// Exact 2 groups actions on a shared Ground. Only independent surfaces
// without a Contract PaintedField need their own host drawing.
// A selectable row is one field, including any accessory controls.
const lists=['item-','latest-episode-','show-','subscription-','followed-','transcript-line','skill-','notebook-line-','launcher-hit','theme-','voice-','computer-','chapter-']
const rowSelector=lists.map(name=>'button[data-testid^="'+name+'"]:not([aria-label="Previous revision"]):not([data-testid="voice-menu"]):not([data-testid="computer-refresh"])').join(',')+',button[data-testid="settings-appearance"],button[data-testid="account-open"],[data-testid="settings-page"] button[data-testid^="menu-"]:not([data-testid="menu-close"]):not([data-testid="menu-done"])'
const queueSelector='[data-testid^="radio-next-"]:has(>button[data-testid^="radio-next-play-"]),[data-testid^="radio-heard-"]:has(>button)'
const selector='[data-testid^="shelf-entry-"],'+queueSelector+','+rowSelector+','+'[data-testid="file-actions"],[data-testid="mail-fields"],[data-testid="account-field"],[data-testid="voices-field"],input:not([data-testid="mail-to"]):not([data-testid="mail-subject"]):not([data-testid="ask-draft"]):not([data-testid="launcher-search"]),textarea:not([data-testid="texture-source"]):not([data-testid="ask-draft"]),[data-testid^="frame-"],[data-testid="ask-panel"],[data-testid="radio-cannot"]'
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
  document.head.append(stylesheet)
  const rules=new Map<HTMLElement,CSSStyleRule>()
  let serial=0
  const known=new Map<HTMLElement,string>()
  const paint=(el:HTMLElement,width:number,height:number)=>{
    const tag=el.dataset.testid||el.tagName
    const frame=tag.startsWith('frame-')
    if(width<2||height<2||frame&&!el.querySelector('[data-testid^="move-"]')){
      el.removeAttribute('data-rothko')
      rules.get(el)?.style.removeProperty('--control-image')
      known.set(el,'')
      return
    }
    const w=Math.ceil(width/4)*4,h=Math.ceil(height/4)*4
    const queue=el.matches(queueSelector)
    // Reuse a small set of contours across the virtual list.
    const row=el.matches(rowSelector)
    const list=queue||row||tag.startsWith('shelf-entry-')
    const seed=list?tag.replace(/\d+$/,n=>String(Number(n)%7)):tag.replace(/-\d+$/, '')
    const sample=tag.startsWith('theme-')?getComputedStyle(el):null
    const swatch=(key:string,fallback:string)=>sample?.getPropertyValue('--sample-'+key).trim()||fallback
    const sampleInks=swatch('inks',inks).replaceAll('|',';')
    const [face,quiet,primary,secondary,onPrimary,positive,negative]=sampleInks.split(';')
    const palette=sample?{...theme,id:tag.slice(6),paper:swatch('paper',paper),paper2:swatch('paper',paper2),fg:face,muted:quiet,accent:primary,accent2:secondary,onAccent:onPrimary,success:positive,danger:negative}:theme
    const tint=sample?groundTones(palette):tones
    const key=seed+'|'+w+'x'+h+'|'+palette.paper+'|'+palette.paper2+'|'+sampleInks
    if(known.get(el)===key&&rules.get(el)?.style.getPropertyValue('--control-image'))return
    const card=row||tag.startsWith('shelf-entry-')||queue||el.matches('[data-testid=mail-fields],[data-testid=voices-field],[data-testid=account-field],input,textarea:not([data-testid="texture-source"]):not([data-testid="ask-draft"]),[data-testid=radio-cannot]')
    const g=groundPaint(seed+'|'+w+'x'+h)
    const body=card?palette.paper2:paper
    const under=(card?(g.warm?tint.glowWarm:tint.glow):(g.warm?tones.deepWarm:tones.deep))
    const halo=(tint.halo||body)
    // Crop the broad outer halo on list items. Spread the softer interior
    // past the neighboring row without enlarging any hit boxes.
    const box=list?[g.bleed-4,g.bleed-3,w+8,h+6].join(' '):'0 0 '+g.fullWidth+' '+g.fullHeight
    let svg='<svg xmlns="http://www.w3.org/2000/svg" viewBox="'+box+'" preserveAspectRatio="none">'
    // Fade the top and bottom over the adjoining paint. Swatches keep
    // their opaque sampled palette for contrast against unrelated themes.
    const blend=list&&!sample
    if(blend)svg+='<linearGradient id="wash" x1="0" y1="0" x2="0" y2="1"><stop stop-color="white" stop-opacity="0"/><stop offset=".16" stop-color="white"/><stop offset=".84" stop-color="white"/><stop offset="1" stop-color="white" stop-opacity="0"/></linearGradient><mask id="blend"><rect width="100%" height="100%" x="'+(g.bleed-4)+'" y="'+(g.bleed-3)+'" fill="url(#wash)"/></mask><g mask="url(#blend)">'
    for(const c of g.coats){
      const color=c.role==='body'?body:c.role==='halo'?halo:under
      // A queue item sits on another field. Carry its pigment through
      // the body and soften the rim so it doesn't read as a border.
      if(list && c.role==='undercoat')continue
      svg+='<path fill="'+color+'" opacity="'+c.opacity+'" d="'+c.d+'"/>'
    }
    if(blend){
      const face=g.coats.filter(c=>c.opacity===1).at(-1)!
      svg+='<path fill="'+under+'" opacity="0.32" d="'+face.d+'"/>'
    }
    if(masks&&!reduced&&g.hasTiles&&tint.brushed){
      const colors=brushPaint(body+'|'+under+'|',palette).coats
      const solid=g.coats.filter(c=>c.opacity===1).at(-1)!
      svg+='<clipPath id="edge"><path d="'+solid.d+'"/></clipPath><g clip-path="url(#edge)">'
      for(const t of g.tiles){
        const bounds='x="'+(t.x+g.bleed)+'" y="'+(t.y+g.bleed)+'" width="'+t.w+'" height="'+t.h+'"'
        svg+='<mask id="m'+t.id+'" mask-type="alpha"><image '+bounds+' preserveAspectRatio="none" href="data:image/png;base64,'+masks[t.id]+'"/></mask><rect '+bounds+' fill="'+colors[t.id].tint+'" mask="url(#m'+t.id+')"/>'
      }
      svg+='</g>'
    }
    if(blend)svg+='</g>'
    let rule=rules.get(el)
    if(!rule){
      const sheet=stylesheet.sheet!
      const slot=sheet.insertRule('[data-rothko="'+(++serial)+'"]{}',sheet.cssRules.length)
      rule=sheet.cssRules[slot] as CSSStyleRule
      rules.set(el,rule)
      el.dataset.rothkoId=String(serial)
    }
    const gap=list&&el.parentElement?parseFloat(getComputedStyle(el.parentElement).rowGap)||0:0
    rule.style.setProperty('--control-outset',list?(8+gap/2)+'px 4px':g.bleed+'px')
    if(row){
      rule.style.setProperty('box-sizing','border-box','important')
      rule.style.setProperty('padding-inline','14px','important')
      rule.style.setProperty('margin-block','0px','important')
      if(!tag.startsWith('chapter-'))rule.style.setProperty('text-align','left','important')
    }
    rule.style.setProperty('--control-image','url("data:image/svg+xml,'+encodeURIComponent(svg+'</svg>')+'")')
    el.setAttribute('data-rothko',el.dataset.rothkoId!)
    known.set(el,key)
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
      if(el.dataset.testid?.startsWith('theme-'))paletteChanges.observe(el,{attributes:true,attributeFilter:['style']})
      sizes.observe(el,{box:'border-box'})
    }
  }
  const discover=(node:Element)=>{
    if(node instanceof HTMLElement&&node.matches(selector))watch(node)
    node.querySelectorAll<HTMLElement>(selector).forEach(watch)
  }
  const observer=new MutationObserver(records=>{
    let removed=false
    for(const record of records){
      for(const node of record.addedNodes)if(node instanceof HTMLElement)discover(node)
      if(record.removedNodes.length)removed=true
    }
    if(removed)for(const el of known.keys())if(!el.isConnected){sizes.unobserve(el);known.delete(el)
      const rule=rules.get(el)
      if(rule){
        const sheet=stylesheet.sheet!
        const i=Array.prototype.indexOf.call(sheet.cssRules,rule)
        if(i>=0)sheet.deleteRule(i)
        rules.delete(el)
      }}
  })
  observer.observe(document.documentElement,{childList:true,subtree:true})
  discover(document.documentElement)
  dispose=()=>{
    observer.disconnect()
    paletteChanges.disconnect();sizes.disconnect()
    stylesheet.remove()
    for(const el of known.keys()){el.removeAttribute('data-rothko');rules.get(el)?.style.removeProperty('--control-image')}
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
