// The pinned native SVG catalogue requires a literal viewBox. Convert the
// measured contourPath (absolute M, relative l) to the same fractional
// positions in a square. Round absolute points so line deltas never drift.
export function hostContour(d:string,width:number,height:number):string {
  const scale=[4096/width,4096/height]
  const point=[0,0], previous=[0,0]
  let axis=0
  return d.replace(/-?[0-9]+(?:\.[0-9]+)?/g,token=>{
    const i=axis
    axis=1-axis
    point[i]+=Number(token)
    const next=Math.round(point[i]*scale[i]*1000)
    const delta=next-previous[i]
    previous[i]=next
    return String(delta/1000)
  })
}
