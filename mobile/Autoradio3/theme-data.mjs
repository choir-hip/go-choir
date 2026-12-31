// Compile the shared data, never the legacy app or its UI bindings.
import fs from 'node:fs'
import { dockPaintFor } from '../AutoradioLab/app-dock.ts'
import { groundTones, groundPaint } from '../AutoradioLab/rothko-field.ts'
import { withAlpha } from '../AutoradioLab/theme-color.ts'
const ids = ['rothko','rothko-daylight','newsprint','depth','gzhel','lantern','signal','chrome-pastel','liquid-metal']
const cards = ids.map(id=>{
 const t=JSON.parse(fs.readFileSync(new URL('../AutoradioLab/themes/'+id+'.json',import.meta.url)))
 const palette=scheme=>{
   const colors=Object.fromEntries(['paper','paper2','fg','muted','accent','accent2','danger','rule','onAccent','success'].map(k=>{
     const c=t.colors[k]
     return [k,typeof c==='string'?c:c[scheme]]
   }))
   const inks=[colors.fg,colors.muted,colors.accent,colors.accent2,colors.onAccent,colors.success,colors.danger].join(";")
   const {stiffness=240,damping=26,mass=1}=t.motion.spring ?? {}
   const spring=`-exact-spring(${stiffness}, ${damping}, ${mass})`
   const data={wingReturn:'translate '+spring,diamondReturn:'scale '+spring,
     elevated:t.field?.fieldElevated ?? colors.paper2,bloom:t.field?.stateBloom ?? 0,
     bloomTransition:'opacity '+t.motion.fast,inks,previewInks:inks.replaceAll(';','|'),id,name:t.name,scheme,...colors,read:t.type.read.startsWith('system-ui')?"ui-serif, 'Iowan Old Style', Charter, Georgia, serif":t.type.read.trim(),radius:parseInt(t.radii.card,10),shadow:t.elevation['2'].shadow||'none',material:t.elevation['2'].material||'solid',fixed:t.schemes.length===1}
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
for(const key of ['fg','paper','paper2','previewInks'])bindings.push('derive default_'+key+' = '+literal(cards[0][0][key]))
// Let the static host see literal families, including every fallback.
const androidSerif=process.argv.includes('--android-serif')
const fontDecl=androidSerif
  ? 'font "Noto Serif":\n  400 = "assets/fonts/NotoSerif-Regular.ttf"\n  400 italic = "assets/fonts/NotoSerif-Italic.ttf"\n  700 = "assets/fonts/NotoSerif-Bold.ttf"\n  700 italic = "assets/fonts/NotoSerif-BoldItalic.ttf"\n\n'
  : ''
const stacks=[...new Set(cards.flat().map(c=>c.read))]
if(stacks.some(stack=>!stack)) throw Error('Empty reading family')
const styles=fontDecl+stacks.map((stack,i)=>{
  const family=androidSerif && /(?:^|,\s*)(?:ui-)?serif(?:\s*,|$)/i.test(stack)?'"Noto Serif", '+stack:stack
  return 'style Reading'+i+':\n  font-family='+literal(family)
}).join('\n\n')
function reading(selector) {
 return stacks.slice(1).reduceRight((rest,stack,i)=>
   '('+selector+' == '+literal(stack)+' ? Reading'+(i+1)+' : '+rest+')','Reading0')
}
// All three preview shortcuts are fixed. Calculate their paint with the
// same address, title and palette as the full client before Exact lowering
// (stage-app.sh runs this for Web, iOS, and Android).
const cardCoats = [1,2].flatMap(tier => [
  ...groundPaint('card|360x420',tier).coats,
  ...groundPaint('dock|120x52',tier).coats,
])
const alpha=new Set([0.1,0.12,...[1,2].flatMap(tier=>groundPaint('card|360x420',tier).coats.map(c=>c.opacity))])
const inks=new Set()
const fills=new Set()
const bloomFills=new Set()
const pigments=new Set()
const docks=[['radio','radio:','Autoradio'],['paper','paper:front','Autopaper'],['textures','textures:','Textures']]
for(const palette of cards.flat()){
 for(const tier of [1,2]) for(const value of groundTones(palette,tier).veil) alpha.add(value)
 const {glow,glowWarm,halo,deep,deepWarm,dabs}=groundTones(palette,2)
 for(const dab of dabs) for(const coat of dab.coats) pigments.add(coat.fill)
 for(const color of [glow,glowWarm,halo,deep,deepWarm,palette.paper,palette.paper2]) inks.add(color)
 // Include scumble halo coats (0.1, 0.12) in addition to standard card/dock coats.
 for(const a of [0.1,0.12]) fills.add(withAlpha(halo,a))
 for(const c of cardCoats){
   const cols=c.role==='body'?[palette.paper2,palette.paper]:c.role==='halo'?[halo]:[glow,glowWarm,deep,deepWarm]
   for(const col of cols) fills.add(withAlpha(col,c.opacity))
   const bcols=c.role==='body'?[palette.elevated]:[palette.accent,palette.accent2]
   for(const col of bcols) bloomFills.add(withAlpha(col,c.opacity))
 }
 for(const tier of [1,2]){
   const veil=groundTones(palette,tier).veil
   const g=groundPaint('bar|392x80~14x8',tier)
   g.coats.forEach((c,i)=>{
     const a=veil[i]??c.opacity
     const cols=c.role==='body'?[palette.paper]:c.role==='halo'?[halo]:[deep,deepWarm]
     for(const col of cols) fills.add(withAlpha(col,a))
   })
 }
 for(const [key,address,title] of docks){
   const {paint}=dockPaintFor(address,title,{...palette,fieldMode:palette.id.startsWith('rothko')?'color-field':''})
   for(const color of [paint.body,paint.undercoat,paint.halo]) inks.add(color)
   for(const c of cardCoats){
     const col=c.role==='body'?paint.body:c.role==='halo'?paint.halo:paint.undercoat
     fills.add(withAlpha(col,c.opacity))
   }
   palette[key+'Paint']=[paint.seed,paint.body,paint.undercoat,paint.halo].join('|')
 }
}
for(const [key] of docks)bindings.push('derive '+key+'Paint = '+choice(key+'Paint','chosenPalette'))
// Shared veilOpacity uses Math.exp and powers. Engine rounding can differ
// at the last bit. Select the nearest original literal, preserving its precision.
function opacity(values){
 if(values.length===1) return literal(values[0])
 const mid=Math.floor(values.length/2)
 const boundary=(values[mid-1]+values[mid])/2
 return '(coat.alpha < '+literal(boundary)+' ? '+opacity(values.slice(0,mid))+' : '+opacity(values.slice(mid))+')'
}
function anyOf(tests){
 if(tests.length===1)return tests[0]
 const mid=Math.floor(tests.length/2)
 return '('+anyOf(tests.slice(0,mid))+' || '+anyOf(tests.slice(mid))+')'
}
function finite(name,values,fallback){
 // Keep the generated Exact expression below the compiler's depth limit.
 if(values.size>12){
   const list=[...values]
   const mid=Math.floor(list.length/2)
   const member=anyOf(list.slice(0,mid).map(v=>name+' == '+literal(v)))
   return '(('+member+') ? '+finite(name,new Set(list.slice(0,mid)),fallback)+' : '+finite(name,new Set(list.slice(mid)),fallback)+')'
 }
 return [...values].reduceRight((rest,v)=>'('+name+' == '+literal(v)+' ? '+literal(v)+' : '+rest+')',fallback)
}
// Translate only the four one-step tray keyframes and the literal choices
// in the full client's tRiseInOf and tRiseOutOf. Refuse a changed shape.
import { transitions, trayTiming, trayExitDuration } from './tray-timing.mjs'
const frames=['tRiseIn','tRiseOut','tFadeIn','tFadeOut'].map(name=>{
 const lines=transitions.split('keyframes '+name+'\n')[1]?.split('\n')
 if(!lines || !/^  (from|to) opacity=0( translate="[^"]+")?$/.test(lines[0]) || lines[1]?.startsWith(' ')) throw Error('Check tray frame '+name)
 return 'keyframes '+name+':\n'+lines[0]
}).join('\n\n')
// Emit one root resource per palette. Exact child reads cannot depend on
// row-local measurements. The default preview shares the first palette.
const previews=ids.map((id,i)=>{
 const value=key=>{
   const [a,b=a]=cards[i]
   return a[key]===b[key]?literal(a[key]):'(darkMode ? '+literal(b[key])+' : '+literal(a[key])+')'
 }
 return `resource preview${i} = fieldLayers("preview-${id}", settingsWidth, 60, ${value('paper2')}, ${value('inks')}, viewport.prefersReducedTransparency, ${value('paper')}, "") when page.platform != "web" && settingsOpen && appearanceOpen as shape FieldLayer[] else empty()`
})
const previewChoice=ids.slice(1).reduceRight((rest,id,i)=>'(card == '+literal(id)+' ? preview'+(i+1)+' : '+rest+')','preview0')
const output=source.replace('// READING_STYLES',styles)
 .replace('// TRAY_KEYFRAMES',frames)
 .replace('animation=trayMotion','animation=(trayFading ? '+trayTiming('Out')+' : '+trayTiming('In')+')')
 .replace('trayFadeMs',trayExitDuration())
 .replaceAll('opacity=coat.alpha','opacity='+opacity([...alpha].sort((a,b)=>a-b)))
 .replace('active ? coat.ink : quietInk','active ? '+finite('coat.ink',pigments,'quietInk')+' : quietInk')
 .replace('fill=coat.ink','fill='+finite('coat.ink',inks,'body'))
 .replace('fill=coat.fill','fill='+finite('coat.fill',fills,'body'))
 .replace('fill=coat.bloomFill','fill='+finite('coat.bloomFill',bloomFills,'"transparent"'))
 .replaceAll('class=settingsRead',process.argv.includes('--web')?'':'class=theme.read')
 .replaceAll('class=theme.read','class='+reading('palette_read'))
 .replaceAll('class=readClass','class='+reading('readClass'))
 .replace('// PREVIEW_FIELDS',previews.join('\n  '))
 .replaceAll('card.layers',previewChoice)
 .replace('// THEME_DATA',bindings.join('\n  '))
 .replaceAll('for card in palettes key=card.id:', 'for card in '+literal(ids)+' key=card:')
 .replace(/theme\.(\w+)/g,(_,k)=>'palette_'+k)
 .replace(/card\.(\w+)/g,(_,k)=>k==='id'?'card':choice(k,'card'))
fs.writeFileSync(file,output)
