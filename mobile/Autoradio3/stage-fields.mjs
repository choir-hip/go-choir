// Native Exact accepts a live path in a literal viewport. Move each loop
// one level up so the same keyed coats draw in order, each with its own
// opacity. Keep the shared path, fill expression, sizing and accessibility.
import {readFileSync,writeFileSync} from 'node:fs'
import {join} from 'node:path'
const root=process.argv[2]
const contract=join(root,'app.contract')
const lines=readFileSync(contract,'utf8').split('\n')
let fields=0,lights=0
for(let i=0;i<lines.length;i++){
  const loop=lines[i].trim()
  if(!loop.startsWith('for coat in layers ')&&!loop.startsWith('for coat in lights.filter('))continue
  const svg=lines[i-1].trim()
  const path=lines[i+1].trim()
  if(!svg.startsWith('svg ')||!svg.endsWith(':')||!path.startsWith('path d=coat.d fill=')||!path.includes(' opacity='))throw Error(loop)
  const indent=lines[i-1].slice(0,-svg.length)
  const [shape,alpha]=path.split(' opacity=')
  const [opacity,tag]=alpha.split(' testId=')
  let frame=svg.slice(0,-1)
  if(frame.includes('viewBox=bounds.view')){
    fields++
    frame=frame.replace('viewBox=bounds.view','viewBox="0 0 4096 4096"')
  }else{
    lights++
    // Keep the original flex centering. Stack the coats inside the
    // measured icon rather than positioning against the button.
    const size=frame.match(/^svg (width=\d+ height=\d+) /)?.[1]
    if(!size)throw Error(frame)
    lines[i-1]=indent+'box position="relative" '+size+' pointer-events="none":\n'+indent+'  '+loop
    lines[i]=indent+'    '+frame+' position="absolute" inset=0 opacity='+opacity+':'
    lines[i+1]=indent+'      '+shape
    continue
  }
  lines[i-1]=indent+loop
  lines[i]=indent+'  '+frame+' opacity='+opacity+':'
  lines[i+1]=indent+'    '+shape+(tag?' testId='+tag:'')
}
if(fields!==2||lights!==1)throw Error('Recheck native SVG coat stages')
// A native layout box can animate a whole SVG. The central diamond and
// the SVG have the same center. Keep contiguous stationary shapes together.
const axis=lines.findIndex(line=>line.trim().startsWith('svg viewBox="0 0 72 20" '))
if(axis<0)throw Error('Missing queue ornament')
const margin=lines[axis].slice(0,lines[axis].indexOf('svg'))
const frame=lines[axis].trim().replace('svg viewBox="0 0 72 20"','box position="relative" overflow="clip"').replace(' fill="none"','')
// SVG translations are in viewBox units. The queue is narrower than
// 72pt at both breakpoints, so meet scales both axes by width / 72.
const size=frame.match(/width=(\(viewport.width < 370 \? 38 : 64\)) height=20/)?.[1]
if(!size)throw Error('Recheck queue ornament coordinate space')
const result=[frame]
let moving=0, stationary=false, end=axis+1
for(;lines[end].startsWith(margin+'  ');end++){
  const shape=lines[end].trim()
  if(!/^(path |circle )/.test(shape))throw Error(shape)
  const transform=shape.match(/ (scale|translate)=.* transition=.*$/)?.[0]??''
  const move=transform.replace(/wingLeft|wingRight/,wing=>wing+' * '+size+' / 72')
  const alpha=shape.match(/ fill-opacity=(\([^)]*\))/)?.[1]
  if(move||!stationary){
    result.push('  box position="absolute" inset=0'+(alpha?' opacity='+alpha:'')+move+':',
      '    svg viewBox="0 0 72 20" width="100%" height="100%" fill="none" aria-hidden=true:')
  }
  if(move)moving++
  stationary=!move
  result.push('      '+shape.replace(transform,'').replace(/ fill-opacity=\([^)]*\)/,'')
    .replace(' transform-box="fill-box" transform-origin="center"',''))
}
if(moving!==5)throw Error('Recheck queue ornament transforms')
lines.splice(axis,end-axis,...result.map(line=>margin+line))
writeFileSync(contract,lines.join('\n'))
const app=join(root,'app.ts')
const source=readFileSync(app,'utf8')
if(source.split('d: coat.d,').length!==2)throw Error('Recheck fieldLayers')
writeFileSync(app,'import {hostContour} from "./field-host"\n'+source.replace('d: coat.d,','d: hostContour(coat.d,g.fullWidth,g.fullHeight),'))
