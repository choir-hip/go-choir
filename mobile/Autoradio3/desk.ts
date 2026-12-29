import {normalizeChoirDeskV4Response} from '../AutoradioLab/choir-desk-v4-model.ts'

export function deskPage(raw:unknown,now:number){
 const v=normalizeChoirDeskV4Response(raw,'','','public',now)
 if(!v||(raw as {tier:string}).tier!=='public')throw Error('Unavailable public readings')
 const rows:{section:string,title:string,detail:string}[]=[]
 for(const [section,claims,charts,graphs,scenes] of [
   ['Briefing',v.briefingClaims,v.briefingCharts,v.briefingGraphs,v.briefingScenes],
   ['Health',v.healthClaims,v.healthCharts,[],v.healthScenes],
   ['Architecture',v.archClaims,[],v.archGraphs,v.archScenes]
 ] as const){
   const add=(title:string,detail:string)=>rows.push({section,title,detail})
   for(const block of claims)for(const row of block.rows)add(row.claim,'')
   for(const chart of charts){
     add(chart.caption,'')
     for(const point of chart.points)add(point.label,point.detail)
   }
   for(const graph of graphs){
     add(graph.caption,'')
     for(const node of graph.nodes)add(node.label,node.detail)
     for(const edge of graph.edges)add(edge.summary,'')
   }
   for(const scene of scenes)add(scene.caption,scene.cues.map(c=>c.summary).join('\n'))
 }
 return {rows,stale:v.stale,measured:v.measuredAt}
}

export async function readDesk(){
 const res=await fetch('https://choir.news/api/desk/choir/textures',{credentials:'omit',redirect:'error',cache:'no-store',referrerPolicy:'no-referrer',signal:AbortSignal.timeout(8000)})
 if(!res.ok)throw Error('Desk unavailable')
 return deskPage(await res.json(),Date.parse(res.headers.get('Date')||''))
}
