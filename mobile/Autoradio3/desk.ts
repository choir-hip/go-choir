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

import {normalizeTelemetry,telemetryView,TELEMETRY_PATH,PUBLIC_TELEMETRY_PATH} from '../AutoradioLab/telemetry-model.ts'

export async function liveDesk(request:typeof fetch,origin:string,owner:string){
 const site='https://choir.news'
 async function read(path:string,privateRead:boolean){
   const res=await request(site+path,{credentials:privateRead?'include':'omit',redirect:'error',
     cache:'no-store',referrerPolicy:'no-referrer',signal:AbortSignal.timeout(8000)})
   if(!res.ok)throw Error('Reading unavailable')
   return {body:await res.json(),now:Date.parse(res.headers.get('Date')||'')}
 }
 async function sameAccount(){
   const {body}=await read('/auth/session',true)
   return body?.authenticated===true && body.user?.id===owner
 }
 async function load(privileged:boolean){
   const {body,now}=await read(privileged?TELEMETRY_PATH:PUBLIC_TELEMETRY_PATH,privileged)
   const doc=normalizeTelemetry(body,now)
   if(!doc||doc.tier!==(privileged?'owner':'public'))throw Error('Unexpected telemetry')
   const v=telemetryView(doc,now)
   const rows:{section:string,title:string,detail:string}[]=[]
   const add=(title:string,detail='')=>rows.push({section:'Live',title,detail})
   add((privileged?'Owner diagnostics':'Public Paper')+' · '+v.healthWord)
   if(v.health.summary)add(v.health.summary)
   if(v.health.newestStoryMin>=0)add('Newest story · '+v.health.newestStoryMin+' min ago')
   if(privileged){
     if(v.health.diskUsedPct>=0)add('Disk used · '+v.health.diskUsedPct+'%')
     if(v.health.pendingRoutes>=0)add('Pending routes · '+v.health.pendingRoutes)
     if(v.health.walMiB>=0)add('Write-ahead log · '+v.health.walMiB+' MiB')
     if(v.health.lastFlushAt)add('Last flush · '+v.health.lastFlushAt)
     for(const c of v.computers)add(c.label+' · '+c.state,[c.role,c.commit,c.rssGiB>=0?c.rssGiB+' GiB memory':'',c.diskUsedPct>=0?c.diskUsedPct+'% disk':''].filter(Boolean).join(' · '))
   }
   for(const source of v.sources)add(source.name+' · '+source.status,source.detail)
   for(const event of v.activity)add(event.title,event.detail)
   return {rows,measured:v.measuredAt,stale:v.stale}
 }
 if(owner && origin===site){
   try{
     if(await sameAccount()){
       const result=await load(true)
       if(await sameAccount())return result
     }
   }catch{ /* No cached private data on refusal or session loss. */ }
 }
 return load(false)
}
