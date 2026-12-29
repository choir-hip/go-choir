// A native HTML input cannot hold a Contract child. Use the same ground
// geometry and brush tiles as PaintedField for its background and those of
// dynamically mounted controls. Never insert children into an Exact node.
import {groundPaint,groundTones,fieldPaint} from '../AutoradioLab/rothko-field.ts'
import {brushPaint} from '../AutoradioLab/rothko-brush.ts'

const selector='button:not([tabindex="-1"]):not([data-testid^="raise-"]),input,textarea,[data-testid^="frame-"],[data-testid="ask-panel"],[data-testid="radio-cannot"],[data-testid="reader-field-expanded"],button[data-testid^="theme-"]>div:first-child'
let dispose:undefined|(()=>void)
export function paintControls(id:string,paper:string,paper2:string,inks:string,reduced:boolean){
  dispose?.()
  dispose=undefined
  if(id!=='rothko'&&id!=='rothko-daylight')return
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
    const extra=el.tagName==='BUTTON'?2:0
    const w=Math.ceil((width+2*extra)/4)*4,h=Math.ceil((height+2*extra)/4)*4
    const seed=tag.replace(/-\d+$/, '')+(el.getAttribute('aria-pressed')==='true'?'-selected':'')
    const key=seed+'|'+w+'x'+h
    if(known.get(el)===key&&rules.get(el)?.style.getPropertyValue('--control-image'))return
    const selected=el.getAttribute('aria-pressed')==='true'&&/^(mode-|voice-)/.test(tag)
    const field=tag==='reader-field-expanded'?fieldPaint(seed,seed,theme):null
    const card=el.matches('input,textarea,[data-testid=radio-cannot]')
    const g=groundPaint((field?.seed??seed)+'|'+w+'x'+h)
    const body=field?.body??(selected?accent:card?paper2:paper)
    const under=field?.undercoat??(card?(g.warm?tones.glowWarm:tones.glow):(g.warm?tones.deepWarm:tones.deep))
    const halo=field?.halo??(selected?accent:tones.halo||body)
    const box='0 0 '+g.fullWidth+' '+g.fullHeight
    let svg='<svg xmlns="http://www.w3.org/2000/svg" viewBox="'+box+'" preserveAspectRatio="none">'
    for(const c of g.coats){
      const color=c.role==='body'?body:c.role==='halo'?halo:under
      svg+='<path fill="'+color+'" opacity="'+c.opacity+'" d="'+c.d+'"/>'
    }
    if(masks&&!reduced&&g.hasTiles&&tones.brushed){
      const colors=brushPaint(body+'|'+under+'|'+(field?fg:''),theme).coats
      const solid=g.coats.filter(c=>c.opacity===1).at(-1)!
      svg+='<clipPath id="edge"><path d="'+solid.d+'"/></clipPath><g clip-path="url(#edge)">'
      for(const t of g.tiles){
        const bounds='x="'+(t.x+g.bleed)+'" y="'+(t.y+g.bleed)+'" width="'+t.w+'" height="'+t.h+'"'
        svg+='<mask id="m'+t.id+'" mask-type="alpha"><image '+bounds+' preserveAspectRatio="none" href="data:image/png;base64,'+masks[t.id]+'"/></mask><rect '+bounds+' fill="'+colors[t.id].tint+'" mask="url(#m'+t.id+')"/>'
      }
      svg+='</g>'
    }
    let rule=rules.get(el)
    if(!rule){
      const sheet=stylesheet.sheet!
      const slot=sheet.insertRule('[data-rothko="'+(++serial)+'"]{}',sheet.cssRules.length)
      rule=sheet.cssRules[slot] as CSSStyleRule
      rules.set(el,rule)
      el.dataset.rothkoId=String(serial)
    }
    rule.style.setProperty('--control-outset',(g.bleed+extra)+'px')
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
  const watch=(el:HTMLElement)=>{
    if(el.dataset.testid==='page-field'||el.parentElement?.dataset.testid==='theme-root')return
    if(!known.has(el)){
      known.set(el,'')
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
      const el=record.target
      if(record.type==='attributes'&&el instanceof HTMLElement&&known.has(el))paint(el,el.offsetWidth,el.offsetHeight)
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
  observer.observe(document.documentElement,{childList:true,subtree:true,attributes:true,attributeFilter:['aria-pressed']})
  discover(document.documentElement)
  dispose=()=>{
    observer.disconnect()
    sizes.disconnect()
    stylesheet.remove()
    for(const el of known.keys()){el.removeAttribute('data-rothko');rules.get(el)?.style.removeProperty('--control-image')}
  }
}
