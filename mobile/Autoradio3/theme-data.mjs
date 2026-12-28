// Compile the shared data, never the legacy app or its UI bindings.
import fs from 'node:fs'
import { dockPaintFor } from '../AutoradioLab/app-dock.ts'
import { groundTones, groundPaint } from '../AutoradioLab/rothko-field.ts'
const ids = ['rothko','rothko-daylight','newsprint','depth','gzhel','lantern','signal','chrome-pastel','liquid-metal']
const cards = ids.map(id=>{
 const t=JSON.parse(fs.readFileSync(new URL('../AutoradioLab/themes/'+id+'.json',import.meta.url)))
 const palette=scheme=>{
   const colors=Object.fromEntries(['paper','paper2','fg','muted','accent','accent2','danger','rule','onAccent','success'].map(k=>{
     const c=t.colors[k]
     return [k,typeof c==='string'?c:c[scheme]]
   }))
   const inks=[colors.fg,colors.muted,colors.accent,colors.accent2,colors.onAccent,colors.success,colors.danger].join(";")
   const data={elevated:t.field?.fieldElevated ?? colors.paper2,bloom:t.field?.stateBloom ?? 0,
     bloomTransition:'opacity '+t.motion.fast,inks,id,name:t.name,scheme,...colors,read:t.type.read.trim(),radius:parseInt(t.radii.card,10),shadow:t.elevation['2'].shadow||'none',material:t.elevation['2'].material||'solid',fixed:t.schemes.length===1}
   for(const [key,value] of Object.entries(data)) if(value==null)throw Error(id+' lacks '+key)
   return {...data,glow:'radial-gradient(ellipse at 15% 0%, '+colors.accent+'22, transparent 70%)'}
 }
 return t.schemes.map(palette)
})
// Static Web requires finite literal arms for styles, including inside a loop.
const file=process.argv[2]
const source=fs.readFileSync(file,'utf8')
const keys=Object.keys(cards[0][0])
const literal=JSON.stringify
function choice(key,selector) {
 const values=cards.map(variants=>{
   const light=variants[0][key], dark=(variants[1]||variants[0])[key]
   return light===dark?literal(light):'(darkMode ? '+literal(dark)+' : '+literal(light)+')'
 })
 return values.slice(1).reduceRight((rest,value,n)=>'('+selector+' == '+literal(ids[n+1])+' ? '+value+' : '+rest+')',values[0])
}
const bindings=keys.map(k=>'derive palette_'+k+' = '+choice(k,'chosenPalette'))
// Let the static host see literal families, including every fallback.
const stacks=[...new Set(cards.flat().map(c=>c.read))]
if(stacks.some(stack=>!stack)) throw Error('Empty reading family')
const styles=stacks.map((stack,i)=>'style Reading'+i+':\n  font-family='+literal(stack)).join('\n\n')
function reading(selector) {
 return stacks.slice(1).reduceRight((rest,stack,i)=>
   '('+selector+' == '+literal(stack)+' ? Reading'+(i+1)+' : '+rest+')','Reading0')
}
// All three preview shortcuts are fixed. Calculate their paint with the
// same address, title and palette as the full client before Web lowering.
const alpha=new Set([1,2].flatMap(tier=>groundPaint('card|360x420',tier).coats.map(c=>c.opacity)))
const inks=new Set()
const docks=[['radio','radio:','Autoradio'],['paper','paper:front','Autopaper'],['textures','textures:','Textures']]
for(const palette of [cards[0][0],cards[1][0]]){
 for(const tier of [1,2]) for(const value of groundTones(palette,tier).veil) alpha.add(value)
 const {glow,glowWarm,halo,deep,deepWarm}=groundTones(palette)
 for(const color of [glow,glowWarm,halo,deep,deepWarm,palette.paper,palette.paper2]) inks.add(color)
 for(const [key,address,title] of docks){
   const {paint}=dockPaintFor(address,title,{...palette,fieldMode:'color-field'})
   for(const color of [paint.body,paint.undercoat,paint.halo]) inks.add(color)
   bindings.push('derive '+key+(palette.id==='rothko'?'Night':'Day')+'Paint = '+literal([paint.seed,paint.body,paint.undercoat,paint.halo].join('|')))
 }
}
// Shared veilOpacity uses Math.exp and powers. Engine rounding can differ
// at the last bit. Select the nearest original literal, preserving its precision.
function opacity(values){
 if(values.length===1) return literal(values[0])
 const mid=Math.floor(values.length/2)
 const boundary=(values[mid-1]+values[mid])/2
 return '(coat.alpha < '+literal(boundary)+' ? '+opacity(values.slice(0,mid))+' : '+opacity(values.slice(mid))+')'
}
function finite(name,values,fallback){
 // Keep the generated Exact expression below the compiler's depth limit.
 if(values.size>12){
   const list=[...values]
   const mid=Math.floor(list.length/2)
   const member=list.slice(0,mid).map(v=>name+' == '+literal(v)).join(' || ')
   return '(('+member+') ? '+finite(name,new Set(list.slice(0,mid)),fallback)+' : '+finite(name,new Set(list.slice(mid)),fallback)+')'
 }
 return [...values].reduceRight((rest,v)=>'('+name+' == '+literal(v)+' ? '+literal(v)+' : '+rest+')',fallback)
}
// Translate only the four one-step tray keyframes and the literal choices
// in the full client's tRiseInOf and tRiseOutOf. Refuse a changed shape.
const transitions=fs.readFileSync(new URL('../AutoradioLab/transitions.contract',import.meta.url),'utf8')
const frames=['tRiseIn','tRiseOut','tFadeIn','tFadeOut'].map(name=>{
 const lines=transitions.split('keyframes '+name+'\n')[1]?.split('\n')
 if(!lines || !/^  (from|to) opacity=0( translate="[^"]+")?$/.test(lines[0]) || lines[1]?.startsWith(' ')) throw Error('Check tray frame '+name)
 return 'keyframes '+name+':\n'+lines[0]
}).join('\n\n')
function trayTiming(direction){
 const line=transitions.split('\n').find(l=>l.startsWith('fn tRise'+direction+'Of('))
 const arms=line?.match(/ = still \? ("[^"]+") : ("[^"]+")$/)
 if(!arms)throw Error('Check tray timing '+direction)
 return '(reduced ? '+arms[1]+' : '+arms[2]+')'
}
function fade(direction){
 const match=trayTiming(direction).match(/"tFade(In|Out) (\d+)ms (ease-in|ease-out) both"/)
 if(!match || match[1]!==direction)throw Error('Check reduced tray '+direction)
 return {ms:match[2],transition:literal('opacity '+match[2]+'ms '+match[3])}
}
const fadeIn=fade('In'), fadeOut=fade('Out')
const output=source.replace('// READING_STYLES',styles)
 .replace('// TRAY_KEYFRAMES',frames)
 .replace('transition=trayTransition','transition=(viewport.prefersReducedMotion ? (trayFading ? '+fadeOut.transition+' : '+fadeIn.transition+') : "none")')
 .replace('animation=trayEnter','animation=(viewport.prefersReducedMotion ? "none" : '+trayTiming('In')+')')
 .replace('after(trayFadeMs,','after('+fadeOut.ms+',')
 .replace('-exact-exit-animation=trayLeave','-exact-exit-animation='+trayTiming('Out'))
 .replaceAll('opacity=coat.alpha','opacity='+opacity([...alpha].sort((a,b)=>a-b)))
 .replace('fill=coat.ink','fill='+finite('coat.ink',inks,'body'))
 .replaceAll('class=theme.read','class='+reading('palette_read'))
 .replaceAll('class=card.read','class='+reading('card.read'))
 .replace('// THEME_DATA',bindings.join('\n  '))
 .replaceAll('for card in palettes key=card.id:', 'for card in '+literal(ids)+' key=card:')
 .replace(/theme\.(\w+)/g,(_,k)=>'palette_'+k)
 .replace(/card\.(\w+)/g,(_,k)=>k==='id'?'card':choice(k,'card'))
fs.writeFileSync(file,output)
