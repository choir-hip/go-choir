// Compile the shared data, never the legacy app or its UI bindings.
import fs from 'node:fs'
const ids = ['rothko','rothko-daylight','newsprint','depth','gzhel','lantern','signal','chrome-pastel','liquid-metal']
const cards = ids.map(id=>{
 const t=JSON.parse(fs.readFileSync(new URL('../AutoradioLab/themes/'+id+'.json',import.meta.url)))
 const palette=scheme=>{
   const colors=Object.fromEntries(['paper','paper2','fg','muted','accent','accent2','danger','rule','onAccent','success'].map(k=>{
     const c=t.colors[k]
     return [k,typeof c==='string'?c:c[scheme]]
   }))
   const inks=[colors.fg,colors.muted,colors.accent,colors.accent2,colors.onAccent,colors.success,colors.danger].join(";")
   const data={inks,id,name:t.name,scheme,...colors,read:t.type.read.trim(),radius:parseInt(t.radii.card,10),shadow:t.elevation['2'].shadow||'none',material:t.elevation['2'].material||'solid',fixed:t.schemes.length===1}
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
const output=source.replace('// READING_STYLES',styles)
 .replaceAll('class=theme.read','class='+reading('palette_read'))
 .replaceAll('class=card.read','class='+reading('card.read'))
 .replace('// THEME_DATA',bindings.join('\n  '))
 .replaceAll('for card in palettes key=card.id:', 'for card in '+literal(ids)+' key=card:')
 .replace(/theme\.(\w+)/g,(_,k)=>'palette_'+k)
 .replace(/card\.(\w+)/g,(_,k)=>k==='id'?'card':choice(k,'card'))
fs.writeFileSync(file,output)
