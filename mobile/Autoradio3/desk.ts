import {normalizeChoirDeskV4Response} from '../AutoradioLab/choir-desk-v4-model.ts'
import {withDeadline} from './timeout-host.ts'

type Item={id:string,target:string,focus:string[],label:string,value:string,detail:string}
type Edge={from:number,to:number,path:string,relation:string}
type Inline={bold:boolean,italic:boolean,mono:boolean,kind:string,text:string,sup:string,source:string,title:string,excerpt:string,url:string}
const SUPER_DIGITS='⁰¹²³⁴⁵⁶⁷⁸⁹'
function superDigits(n:number):string{return String(n).replace(/[0-9]/g,d=>SUPER_DIGITS.charAt(Number(d)))}
export function superLabel(label:string):string{
 return label.replace(/[0-9]/g,d=>SUPER_DIGITS.charAt(Number(d))).replace(/,\s+/g,',\u202F')
}
type GridRow={cells:{text:string,numeric:boolean,date:string}[]}
export type Panel={runs:Inline[],grid:GridRow[],initial:ReturnType<typeof displayScenario>,model:string,image:string,alt:string,block:string,section:string,kind:string,title:string,detail:string,items:Item[],edges:Edge[],bars:{x:number,y:number,w:number,h:number}[],lines:{d:string}[],dots:{x:number,y:number}[]}
function panel(section:string,kind:string,title:string,detail=''):Panel{
 return {runs:[],grid:[],initial:{params:[],outs:[]},model:'',image:'',alt:'',block:'',section,kind,title,detail,items:[],edges:[],bars:[],lines:[],dots:[]}
}

// Keep the document order. A separate return lane lets cycles and skipped
// stages bypass the intervening nodes, including in a narrow desktop frame.
function connector(from:number,to:number){
 const y=24+from*48, end=24+to*48
 if(to===from+1)return `M38 ${y+7}V${end-9}m-4 -5l4 5 4 -5`
 if(from===to)return `M38 ${y-7}c0 -22 -32 -22 -32 0q0 7 8 7H29m-5 -4l5 4 -5 4`
 const x=from<to?16:4,step=from<to?8:-8
 return `M31 ${y}H${x+8}Q${x} ${y} ${x} ${y+step}V${end-step}Q${x} ${end} ${x+8} ${end}H29m-5 -4l5 4 -5 4`
}

export function deskPage(raw:unknown,now:number){
 const v=normalizeChoirDeskV4Response(raw,'','','public',now)
 if(!v||(raw as {tier:string}).tier!=='public')throw Error('Unavailable public readings')
 const rows:Panel[]=[]
 for(const [section,claims,charts,graphs,scenes] of [
   ['Briefing',v.briefingClaims,v.briefingCharts,v.briefingGraphs,v.briefingScenes],
   ['Health',v.healthClaims,v.healthCharts,[],v.healthScenes],
   ['Architecture',v.archClaims,[],v.archGraphs,v.archScenes]
 ] as const){
   for(const block of claims)for(const row of block.rows)rows.push(panel(section,'claim',row.claim))
   rows.push(...visualPanels(section,{charts:[...charts],graphs:[...graphs],scenes}))

 }
 return {rows,stale:v.stale,measured:v.measuredAt}
}

export async function readDesk(request:typeof fetch=fetch){
 const res=await request('https://choir.news/api/desk/choir/textures',{credentials:'omit',redirect:'error',cache:'no-store',referrerPolicy:'no-referrer',...withDeadline(8000)})
 if(!res.ok)throw Error('Desk unavailable')
 return deskPage(await res.json(),Date.parse(res.headers.get('Date')||''))
}

import {normalizeTelemetry,telemetryView,TELEMETRY_PATH,PUBLIC_TELEMETRY_PATH} from '../AutoradioLab/telemetry-model.ts'

export async function liveDesk(request:typeof fetch,origin:string,owner:string){
 const site='https://choir.news'
 async function read(path:string,privateRead:boolean){
   const res=await request(site+path,{credentials:privateRead?'include':'omit',redirect:'error',
     cache:'no-store',referrerPolicy:'no-referrer',...withDeadline(8000)})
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
   const rows:Panel[]=[]
   const add=(title:string,detail='')=>rows.push(panel('Live','reading',title,detail))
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


import {refsOfBlock,spanText,genericText,scenarioView,corpusImageURL,publicView,toTyped,typedText,v4View,V2_SCHEMA,V4_SCHEMA,type Obj,type TypedBlock,type V4ViewOut} from '../AutoradioLab/texture-v2.ts'
function visualPanels(section:string,{charts,graphs,scenes}:Pick<V4ViewOut,'charts'|'graphs'|'scenes'>){
 const rows:Panel[]=[]
   for(const chart of charts){
     const p=panel(section,'chart',chart.caption)
     p.block=chart.block
     if(!section)p.detail=[chart.axisDetail,...chart.annotations.map(a=>a.text)].filter(Boolean).join('\n')
     p.items=chart.points.map(pt=>({id:pt.series,target:'',focus:[],label:pt.axis==='FreshMin'?'Minutes ago':pt.axis==='Sampled'?'Stories':pt.axis,value:pt.value,detail:pt.detail.endsWith(': '+pt.value)?pt.detail.slice(0,-pt.value.length-2):pt.detail}))
     // Counts and elapsed time have no common quantitative axis.
     if(!chart.points.some(pt=>pt.axis==='FreshMin')||chart.points.length===1){
       p.bars=chart.bars
       p.lines=chart.lines
       p.dots=chart.dots
     }
     rows.push(p)
   }
   for(const graph of graphs){
     const p=panel(section,'graph',graph.caption)
     const index=new Map(graph.nodes.map((node,i)=>[node.id,i]))
     p.block=graph.block
     p.items=graph.nodes.map(node=>({id:node.id,target:'',focus:[],label:node.label,value:node.status==='neutral'?node.group:node.status,detail:node.detail.replace(node.label+' (neutral): ','')}))
     for(const edge of graph.edges){
       const from=index.get(edge.from),to=index.get(edge.to)
       if(from===undefined||to===undefined)continue
       p.edges.push({from,to,path:connector(from,to),relation:edge.relation})
     }
     rows.push(p)
   }
   for(const scene of scenes){
     const p=panel(section,'scene',scene.caption)
     p.block=scene.block
     p.items=scene.cues.map((c,i)=>({id:c.id,target:c.target,focus:c.focus,label:'Step '+(i+1),value:'',detail:c.words}))
     rows.push(p)
   }
 return rows
}

export function documentPanels(schema:string,nodes:unknown,visibleToAll:boolean,entities:unknown=[]):Panel[]{
 if((schema!==V2_SCHEMA&&schema!==V4_SCHEMA)||!Array.isArray(nodes))return []
 const raw=nodes.filter((n):n is Obj=>!!n&&typeof n==='object'&&!Array.isArray(n))
 const content=visibleToAll?publicView(raw):raw
 const seen=new Set<string>()
 const ordered=content.map((node,i)=>{
   const original=node.id||(node.attrs as Obj)?.id
   let id=typeof original==='string'&&original?original:'block-'+i
   while(seen.has(id))id+='-'
   seen.add(id)
   return {node,block:toTyped(node,id,schema)}
 })
 const typed=ordered.map(row=>row.block).filter((b):b is TypedBlock=>!!b)
 const figures=new Map(visualPanels('',v4View(typed,'')).map(p=>[p.block,p]))
 const rows:Panel[]=[]
 const numbers=new Map<string,number>()
 const links=new Map<string,{title:string,url:string}>()
 if(!visibleToAll&&Array.isArray(entities))for(const entity of entities){
   const id=entity?.source_entity_id,uri=entity?.target?.uri
   if(typeof id!=='string'||!id||typeof uri!=='string')continue
   try{
     const target=new URL(uri)
     if(target.protocol!=='https:'||target.username||target.password)continue
     const label=entity.display?.title||entity.display?.label
     links.set(id,{title:typeof label==='string'&&label.trim()?label:target.hostname,url:target.href})
   }catch{/* Source without a web destination. */}
 }
 function inline(row:Panel,kind:string,text:string,source='',marks:string[]=[]){
   let sup=''
   if(source){
     let prev=row.runs.at(-1)
     while(prev && !prev.source && /^[ \t]+$/.test(prev.text)){
       row.runs.pop()
       prev=row.runs.at(-1)
     }
     if(prev?.source===source)return
     if(!numbers.has(source))numbers.set(source,numbers.size+1)
     const num=numbers.get(source)!
     text=String(num)
     sup=superDigits(num)
     if(prev?.source){
       row.runs.push({kind:'text',text:'\u2060\u202F\u2060',sup:'',source:'',title:'',excerpt:'',url:'',bold:false,italic:false,mono:false})
     }else if(prev && !prev.source && prev.text){
       prev.text=prev.text.replace(/[ \t]+$/,'')
       if(prev.text && !prev.text.endsWith('\n') && !prev.text.endsWith('\u2060'))prev.text+='\u2060'
     }
   }else if(row.runs.at(-1)?.source && /^[,.;:!?)]/.test(text)){
     text='\u2060'+text
   }
   if(text)row.runs.push({kind,text,sup,source,title:'',url:'',excerpt:'',...links.get(source),
     bold:row.kind==='heading'||kind==='strong'||marks.includes('strong'),
     italic:row.kind==='blockquote'||kind==='emph'||marks.some(m=>m==='emphasis'||m==='em'||m==='italic'),
     mono:row.kind==='code_block'||kind==='code'||marks.includes('code')})
 }
 function prose(n:Obj,row:Panel,depth=0){
   if(depth>20)return
   const attrs=n.attrs as Obj|undefined
   if(n.type==='source_ref'&&typeof attrs?.source_entity_id==='string')inline(row,'ref','',attrs.source_entity_id)
   if(n.type==='hard_break')inline(row,'text','\n')
   if(typeof n.text==='string'){
     const marks=Array.isArray(n.marks)?n.marks.map(m=>m?.type):[]
     inline(row,'text',n.text,'',marks)
   }
   if(Array.isArray(n.content))n.content.forEach((child,i)=>{
     if(!child||typeof child!=='object')return
     if(i&&['list_item','paragraph'].includes(child.type))inline(row,'text','\n')
     if(n.type==='bullet_list'||n.type==='ordered_list')inline(row,'text',n.type==='bullet_list'?'•  ':String((Number(attrs?.start)||1)+i)+'.  ')
     prose(child,row,depth+1)
   })
 }
 for(const {node,block:b} of ordered){
   if(!b){
     const tag=String(node.type)
     const row=panel('',['heading','blockquote','bullet_list','ordered_list','code_block','horizontal_rule','embed'].includes(tag)?tag:'paragraph','')
     if(tag==='embed'){
       const title=(node.attrs as Obj)?.title
       row.title=typeof title==='string'?title:'Attachment'
     }else prose(node,row)
     if(!row.runs.length&&!row.title)row.detail=genericText(node)
     if(row.runs.length||row.detail||row.title||tag==='horizontal_rule')rows.push(row)
     continue
   }
   if(b.para){
     const row=panel('','para','')
     for(const span of b.para.spans){
       inline(row,span.kind,spanText(span))
       if(span.kind==='qty'&&span.as_of)inline(row,'date',' ('+span.as_of+')')
       if(span.ref&&['ref','quote','qty'].includes(span.kind))inline(row,'ref','',span.ref.source_entity_id)
     }
     rows.push(row)
     continue
   }
   function attribute(row:Panel,refs:{source_entity_id:string}[]){
     for(const id of new Set(refs.map(r=>r.source_entity_id)))if(id)inline(row,'ref','',id)
     return row
   }
   const figure=figures.get(b.id)
   if(figure){rows.push(attribute(figure,refsOfBlock(b)));continue}
   if(b.claims){
     for(const r of b.claims.rows)rows.push(attribute({...panel('','claim',r.claim,[r.verdict,r.as_of].filter(Boolean).join(' · ')),block:b.id,section:r.id},r.refs))
     continue
   }
   const row=panel('',b.type,'',typedText(b))
   row.block=b.id
   if(b.scenario){
     row.title=b.scenario.caption
     row.model=JSON.stringify(b)
     row.initial=displayScenario(scenarioView([b],{}))
     row.detail=''
   }else if(b.figure){
     row.title=b.figure.caption
     row.image=corpusImageURL(b.figure.image)
     row.alt=b.figure.alt
     row.detail=row.image?'':row.alt
   }else if(b.matrix){
     const m=b.matrix
     row.title=m.caption||''
     row.detail=''
     row.grid=[{cells:m.columns.map(c=>({text:c.label,numeric:c.numeric,date:''}))},...m.rows.map(r=>({cells:r.cells.map((c,i)=>({
       text:c.value+(c.unit?(/^[\p{L}\p{N}]/u.test(c.unit)?' ':'')+c.unit:''),numeric:m.columns[+i].numeric,date:c.as_of||''
     }))}))]
   }else if(b.timeline){
     row.detail=''
     row.items=b.timeline.events.map((e,i)=>({id:String(i),target:'',focus:[],label:[e.at,e.status,e.resolves_by].filter(Boolean).join(' · '),value:'',detail:e.text}))
   }
   rows.push(attribute(row,refsOfBlock(b)))
 }
 return rows
}

export function evaluatePanel(model:string,values:{key:string,value:number}[]){
 return displayScenario(scenarioView([JSON.parse(model)],Object.fromEntries(values.map(v=>[v.key,v.value]))))
}

function displayScenario({params,outs}:ReturnType<typeof scenarioView>){
 return {
   params:params.map(({key,name,text,unit,down,up,atMin,atMax,moved,assumption,sourced,entity})=>({key,name,text,unit,down,up,atMin,atMax,moved,assumption,sourced,entity})),
   outs:outs.map(({name,text,unit,ok,error})=>({name,text,unit,ok,error})),
 }
}

export function tablePanel(rows:string[][],cut:boolean):Panel{
 const sample=rows.slice(0,300)
 const columns=Math.max(...sample.map(r=>r.length))
 const width=Math.min(columns,12)
 const label=cut||rows.length>300||columns>width?'Preview · '+sample.length+' rows × '+width+' columns':''
 const table=panel('file','matrix',label)
 table.grid=sample.map(row=>({cells:Array.from({length:width},(_,i)=>{
   const text=row[+i]??''
   return {text,numeric:/^[+-]?\d+(?:\.\d+)?%?$/.test(text),date:''}
 })}))
 return table
}
