import chart from "./desk-chart.test.json"
import {test,expect} from 'bun:test'
import {fallbackChoirDeskV4Bundles} from '../AutoradioLab/choir-desk-v4-model.ts'
import {deskPage,superLabel} from './desk.ts'
const sample={schemaVersion:'choir.desk.textures.v4',tier:'public',textures:fallbackChoirDeskV4Bundles(),measuredAt:'2026-12-29T06:00:00Z'}
test('all public panels evaluate, stale is explicit, owner and incomplete bundles refuse',()=>{
 const view=deskPage(sample,Date.parse(sample.measuredAt))
 expect(view.stale).toBe(false)
 for(const name of ['Briefing','Health','Architecture'])expect(view.rows.some(row=>row.section===name)).toBe(true)
 expect(deskPage(sample,0).stale).toBe(true)
 expect(()=>deskPage({...sample,tier:'owner'},0)).toThrow()
 expect(()=>deskPage({...sample,textures:sample.textures.slice(1)},0)).toThrow()
})

import {liveDesk} from './desk.ts'
const reading={schemaVersion:'choir.telemetry.v0',tier:'public',measuredAt:sample.measuredAt,stale:false,
 sources:[],computers:[],activity:[],health:{status:'ok',summary:'Public reading',newestStoryMin:4,
 diskUsedPct:-1,walMiB:-1,pendingRoutes:-1,lastFlushAt:''}}
test('public live telemetry has no credentials, no private tier and fails stale without time',async()=>{
 const request=async(url,opts)=>{
   expect(url.endsWith('/public-telemetry')).toBe(true)
   expect(opts.credentials).toBe('omit')
   return Response.json(reading)
 }
 expect((await liveDesk(request,'','')).stale).toBe(true)
 for(const invalid of [{...reading,tier:'owner'},{...reading,health:{...reading.health,diskUsedPct:33}}]){
   await expect(liveDesk(async()=>Response.json(invalid),'','')).rejects.toThrow()
 }
})
test('owner readings require matching session on both sides, otherwise use the public route',async()=>{
 for(const mode of ['switch','refused','ok']){
   let checks=0
   const request=async(url,opts)=>{
     if(url.endsWith('/public-telemetry'))return Response.json(reading)
     expect(opts.credentials).toBe('include')
     if(url.endsWith('/auth/session'))return Response.json({authenticated:true,user:{id:++checks===2&&mode==='switch'?'other':'me'}})
     return mode==='refused'?new Response('',{status:403}):Response.json({...reading,tier:'owner',health:{...reading.health,summary:'Private detail'}})
   }
   const result=await liveDesk(request,'https://choir.news','me')
   expect(JSON.stringify(result).includes('Private detail')).toBe(mode==='ok')
 }
})

test('Texture panels keep directed edges, selectable values and scene steps',()=>{
 const textures=fallbackChoirDeskV4Bundles()
 textures[0].bodyDoc.doc.content.push(chart)
 const {rows}=deskPage({...sample,textures},Date.parse(sample.measuredAt))
 const graph=rows.find(r=>r.kind==='graph')!
 const cue=rows.find(r=>r.kind==='scene')!.items[0]
 expect(cue.target).toBe(graph.block)
 expect(graph.items.some(item=>cue.focus.includes(item.id))).toBe(true)
 expect(graph.items.length).toBeGreaterThan(1)
 expect(graph.edges.length).toBeGreaterThan(0)
 for(const edge of graph.edges){
   expect(graph.items[edge.from]).toBeDefined()
   expect(graph.items[edge.to]).toBeDefined()
   expect(edge.path).toContain('M')
 }
 expect(rows.find(r=>r.kind==='chart')!.items[0].value).not.toBe('')
 expect(rows.find(r=>r.kind==='scene')!.items[0].detail).not.toMatch(/^\[/)
})

import {documentPanels} from './desk.ts'
test('public documents filter claims before building ordered graphics',()=>{
 const nodes=[{type:'claims',id:'claims',rows:[{claim:'Secret',verdict:'unsupported'},{claim:'Visible',verdict:'supported'}]},chart]
 const view=documentPanels('choir.texture_doc.v4',nodes,true)
 expect(view.map(v=>v.kind)).toEqual(['claim','chart'])
 expect(JSON.stringify(view)).not.toContain('Secret')
 expect(view[1].bars.length).toBe(2)
 expect(documentPanels('choir.texture_doc.v2',nodes,false).filter(v=>v.kind==='claim')).toHaveLength(2)
})

import {evaluatePanel} from './desk.ts'
test('scenario changes stay local and only corpus image IDs render',()=>{
 const scenario={type:'scenario',id:'s',caption:'Distance',as_of:'2026-01-01',params:[{name:'d',unit:'km',min:0,max:20,default:5,assumption:true}],outputs:[{name:'travel',unit:'km',expr:{op:'param',name:'d'}}]}
 const figure={type:'figure',id:'f',image:'https://example.invalid',alt:'Mountain',caption:'Summit',ref:{source_entity_id:'src'}}
 const [s,invalid,valid]=documentPanels('choir.texture_doc.v2',[scenario,figure,{...figure,id:'g',image:'img-'+'a'.repeat(64)}],true)
 expect(evaluatePanel(s.model,[]).outs[0].text).toBe('5')
 expect(evaluatePanel(s.model,[{key:'s/d',value:6}]).outs[0].text).toBe('6')
 expect(invalid.image).toBe('')
 expect(valid.image).toContain('/api/platform/images/img-')
})

import corpus from '../fixtures/texture-v2/projection.json'
test('mixed reading preserves reference markers, grid cells and chart annotations',()=>{
 function read(prefix:string){
  const doc=corpus.cases.find(c=>c.name.startsWith(prefix))!.body_doc
  return documentPanels(doc.schema,doc.doc.content,true)
 }
 const all=read('every block kind')
 const para=all.find(p=>p.kind==='para')!
 expect(para.runs.some(r=>r.source==='src_a')).toBe(true)
 const matrix=all.find(p=>p.kind==='matrix')!
 expect(matrix.grid[0].cells[0].text).toBe('Line')
 expect(matrix.grid.length).toBeGreaterThan(1)
 const prose=read('the v1 prose subset')
 expect(prose.map(p=>p.kind)).toEqual(['heading','paragraph','bullet_list','ordered_list','blockquote','code_block','horizontal_rule','embed'])
 expect(prose[1].runs.map(r=>r.text).join('')).toContain('\u20601')
 expect(prose[1].runs.find(r=>r.source)?.sup).toBe('¹')
 expect(prose[1].runs.find(r=>r.source)?.text).toBe('1')
 expect(JSON.stringify(read('v4 visualizations'))).toContain('Batch landed')
})

test('mixed marks and public evidence stay attached to the visible block',()=>{
 const ref={source_entity_id:'one'}, secret={source_entity_id:'secret'}
 const nodes=[{type:'paragraph',content:['strong','emphasis','code','code strong','code emphasis','strong emphasis code'].map(text=>({type:'text',text,marks:text.split(' ').map(type=>({type}))}))},
 {type:'claims',id:'c',rows:[{claim:'True',verdict:'supported',refs:[ref]},{claim:'Hidden',verdict:'unsupported',refs:[secret]}]},chart]
 const rows=documentPanels('choir.texture_doc.v4',nodes,true)
 expect(rows[0].runs.map(r=>[r.bold,r.italic,r.mono])).toEqual([
  [true,false,false],[false,true,false],[false,false,true],[true,false,true],[false,true,true],[true,true,true]
 ])
 expect(rows[1].runs.map(r=>r.source)).toEqual(['one'])
 expect(rows[2].runs.map(r=>r.source)).toEqual(['src_paper'])
 expect(JSON.stringify(rows)).not.toContain('secret')
 const entities=[{...ref,target:{uri:'https://example.invalid/one'},display:{title:'Source'}},{...secret,target:{uri:'javascript:void(0)'}}]
 const owner=documentPanels('choir.texture_doc.v4',nodes,false,entities)
 expect(owner[1].runs[0].url).toBe('https://example.invalid/one')
 expect(owner[2].runs[0].url).toBe('')
})

test('desk inline citations glue across whitespace text nodes, punctuation, paragraph starts and multi-number labels',()=>{
 const nodes=[
   {type:'paragraph',content:[
     {type:'source_ref',attrs:{source_entity_id:'s1'}},
     {type:'text',text:' Lead   '},
     {type:'source_ref',attrs:{source_entity_id:'s1'}},
     {type:'text',text:' '},
     {type:'source_ref',attrs:{source_entity_id:'s1'}},
     {type:'text',text:'   '},
     {type:'source_ref',attrs:{source_entity_id:'s2'}},
     {type:'text',text:'.'},
   ]},
 ]
 const [row]=documentPanels('choir.texture_doc.v4',nodes,true)
 expect(row.runs.some(r=>r.text==='')).toBe(false)
 expect(row.runs.map(r=>r.text).join('')).toBe('1 Lead\u20601\u2060\u202F\u20602\u2060.')
 expect(row.runs.filter(r=>r.source).map(r=>[r.text,r.sup])).toEqual([['1','¹'],['1','¹'],['2','²']])
 expect(superLabel('2, 12')).toBe('²,\u202F¹²')
})
