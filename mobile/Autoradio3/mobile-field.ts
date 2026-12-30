// Native Exact admits literal SVG paths and view boxes. Compile the same
// tier-one grounds as Web once, with room for the feather around each body.
import {groundPaint, groundTones} from '../AutoradioLab/rothko-field.ts'
import theme from '../AutoradioLab/themes/rothko.json'
import {readFileSync,writeFileSync} from 'node:fs'

const file=process.argv[2]
const colors=theme.colors
const tones=groundTones(colors,1)
const text=readFileSync(file,'utf8').replace(/^( +)\/\/ ground (on-air|paper-row|up-next)$/gm,(_,indent,name)=>{
  const w=344,h=name==='on-air'?260:name==='paper-row'?188:76
  const g=groundPaint(`${name}|${w}x${h}`,1)
  const inset=g.bleed-8
  const svg=[`svg position="absolute" inset=0 width="100%" height="100%" viewBox="${inset} ${inset} ${w+16} ${h+16}" preserveAspectRatio="none" pointer-events="none" aria-hidden=true:`]
  for(const coat of g.coats){
    const ink=coat.role==='body'?colors.paper2:coat.role==='halo'?tones.halo:g.warm?tones.glowWarm:tones.glow
    svg.push(`  path d="${coat.d}" fill="${ink}" opacity=${coat.opacity.toFixed(4)}`)
  }
  return svg.map(line=>indent+line).join('\n')
})
writeFileSync(file,text)
