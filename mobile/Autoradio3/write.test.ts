// Wrong origin, owner, computer, parent, readback and ambiguous delivery
// must never create a second write or mark someone else's content as saved.
import {test,expect} from 'bun:test'
import {writeDocument} from './write.ts'
function setup(mode=''){
 let head='old'
 const posts:any[]=[]
 const run=writeDocument(async (url,init)=>{
   const path=new URL(String(url)).pathname
   if(path==='/auth/session')return Response.json({authenticated:true,user:{id:mode==='changed'?'b':'a'}})
   if(path==='/api/compute/status')return Response.json({computers:[{computer_id:'c',current:true}]})
   expect(new Headers(init?.headers).get('X-Choir-Computer')).toBe('c')
   if(init?.method==='POST'){
     posts.push(JSON.parse(String(init.body)))
     if(Number(mode))return Response.json({},{status:Number(mode)})
     if(path==='/api/texture/documents-scoped'){
       if(mode==='lost-create')throw Error()
       head=''
       return Response.json({doc_id:'d',owner_id:'a',title:'Title'},{status:201})
     }
     if(mode==='conflict')return Response.json({},{status:409})
     head='new'
     if(mode==='lost')throw Error()
     return Response.json({doc_id:'d',revision_id:head},{status:201})
   }
   if(path==='/api/texture/documents/d')return Response.json({doc_id:'d',current_revision_id:head,trajectory_id:'t',title:'Title'})
   if(path==='/api/texture/lifecycle/t')return Response.json({trajectory:{lifecycle_version:6}})
   if(path==='/api/texture/revisions/old'&&mode==='literal')return Response.json({doc_id:'d',revision_id:head,content:'[1]',owner_literal:true})
   if(path==='/api/texture/revisions/old'&&['cited','typed','missing'].includes(mode))return Response.json({doc_id:'d',revision_id:head,content:'Grounded[1]',source_entities:mode==='missing'?[]:entities,metadata:{unused_source_entity_ids:['extra']},body_doc:{schema:mode==='typed'?'choir.texture_doc.v4':'choir.texture_doc.v1',doc:{type:'doc',attrs:{id:'d'},content:[{type:'paragraph',attrs:{id:'p'},content:[{type:'text',text:'Grounded'},{type:'source_ref',attrs:{id:'ref',source_entity_id:'src',display_mode:'numbered_ref'}}]}]}}})
   if(path==='/api/texture/revisions/'+head)return Response.json({doc_id:'d',revision_id:head,content:head==='old'?'Before':mode==='wrong'?'Other':mode==='literal'?'Source: [1]\nNext':mode==='cited'?'Grounded[1]\n\nAfter':'After',parent_revision_id:head==='new'?'old':''})
   throw Error(path)
 },'https://choir.news')
 return {run,posts}
}
test('explicit save carries the frozen base and lifecycle and reads the result back',async()=>{
 for(const mode of ['','lost']){
   const {run,posts}=setup(mode)
   expect((await run('a','c','d','old','Title','After')).state).toBe('saved')
   expect(posts).toHaveLength(1)
   expect(posts[0]).toMatchObject({expected_owner:'a',expected_computer:'c',parent_revision_id:'old',expected_lifecycle_version:6,content:'After'})
   expect(posts[0].idempotency_key).toBeTruthy()
 }
})
test('owner, computer and base changes stop before dispatch',async()=>{
 for(const [mode,computer,base] of [['changed','c','old'],['','different','old'],['','c','stale']]){
   const {run,posts}=setup(mode)
   expect((await run('a',computer,'d',base,'Title','After')).state).not.toBe('saved')
   expect(posts).toHaveLength(0)
 }
})
test('wrong readback and conflict retain the edit',async()=>{
 for(const mode of ['wrong','conflict']){
   const {run,posts}=setup(mode)
   expect((await run('a','c','d','old','Title','After')).state).toBe(mode==='wrong'?'unknown':'conflict')
   expect(posts).toHaveLength(1)
 }
})
test('create is one explicit request, uncertain delivery never repeats',async()=>{
 for(const mode of ['','lost-create']){
   const {run,posts}=setup(mode)
   expect((await run('a','c','','','Title','')).state).toBe(mode?'unknown':'created')
   expect(posts).toEqual([{title:'Title',expected_owner:'a',expected_computer:'c'}])
 }
})
test('an empty document uses the server first-writer precondition',async()=>{
 const posted:any[]=[]
 const run=writeDocument(async(url,init)=>{
  const path=new URL(String(url)).pathname
  if(path==='/auth/session')return Response.json({authenticated:true,user:{id:'a'}})
  if(path==='/api/compute/status')return Response.json({computers:[{computer_id:'c',current:true}]})
  if(init?.method==='POST'){
    posted.push(JSON.parse(String(init.body)))
    return Response.json({},{status:409})
  }
  return Response.json({doc_id:'d'})
 },'https://choir.news')
 expect((await run('a','c','d','','Title','First')).state).toBe('conflict')
 expect(posted[0].expect_empty).toBe(true)
 expect(posted[0].parent_revision_id).toBeUndefined()
})
const entities=['src','extra'].map(source_entity_id=>({source_entity_id,target:{kind:'web_url',uri:'https://example.com/'+source_entity_id},selectors:[{kind:'text_quote',data:{exact:'Grounded'}}],display:{mode:'numbered_ref',title:'Story'},evidence:{state:'confirms',open_surface:'source'},provenance:{created_by:'runtime',source_system:'test'}}))
test('cited text keeps entities and refs, literal text uses plain edit, unknown schemas stay intact',async()=>{
 for(const mode of ['cited','literal','typed','missing']){
  const {run,posts}=setup(mode)
  const words=mode==='literal'?'Source: [1]\r\nNext\n':'Grounded[1]\n\nAfter'
  const result=await run('a','c','d','old','Title',words)
  if(mode==='typed'||mode==='missing'){expect(result.state).toBe('unsupported'); expect(posts).toHaveLength(0)}
  if(mode==='literal'){expect(result.state).toBe('saved');expect(posts[0].content).toBe('Source: [1]\nNext');expect(posts[0].body_doc).toBeUndefined()}
  if(mode==='cited'){expect(result.state).toBe('saved');expect(posts[0].metadata).toEqual({unused_source_entity_ids:['extra']});expect(posts[0].source_entities).toEqual(entities);expect(JSON.stringify(posts[0].body_doc)).toContain('source_ref');expect(posts[0].content).toBe(words)}
 }
})
test('definitive create and edit refusals explain recovery',async()=>{
 for(const [code,state] of Object.entries({400:'invalid',401:'auth',403:'auth',404:'gone',413:'large',429:'busy'})){
  for(const id of ['','d']){
   const {run,posts}=setup(code)
   expect((await run('a','c',id,id?'old':'','Title','After')).state).toBe(state)
   expect(posts).toHaveLength(1)
  }
 }
})
test('changing or removing the displayed reference refuses before dispatch',async()=>{
 for(const words of ['Grounded','Grounded[2]','Grounded[1][1]']){
  const {run,posts}=setup('cited')
  expect((await run('a','c','d','old','Title',words)).state).toBe('unsupported')
  expect(posts).toHaveLength(0)
 }
})

test('one Save names the document from its body and verifies the first revision without recreating',async()=>{
 for(const mode of ['ok','lost','refused','changed','conflict']){
   const posts:any[]=[]
   let head='',owner='a'
   const run=writeDocument(async(url,init)=>{
     const path=new URL(String(url)).pathname
     if(path==='/auth/session')return Response.json({authenticated:true,user:{id:owner}})
     if(path==='/api/compute/status')return Response.json({computers:[{computer_id:'c',current:true}]})
     if(init?.method==='POST'){
       posts.push(init.body)
       if(path==='/api/texture/documents-scoped'){
         if(mode==='changed')owner='b'
         if(mode==='lost')throw Error()
         return Response.json({doc_id:'made',owner_id:'a'},{status:201})
       }
       if(path!=='/api/texture/documents/made/revisions')throw Error(path)
       if(mode==='refused'||mode==='conflict')return Response.json({},{status:mode==='refused'?400:409})
       head='first'
       return Response.json({doc_id:'made',revision_id:head},{status:201})
     }
     if(path.endsWith('/made'))return Response.json({doc_id:'made',title:'Fresh document',current_revision_id:head})
     return Response.json({doc_id:'made',revision_id:head,content:'# Fresh document\n\nWords'})
   },'https://choir.news')
   const result=await run('a','c','','','','# Fresh document\n\nWords')
   expect(posts.map(x=>JSON.parse(x))).toEqual([{title:'Fresh document',expected_owner:'a',expected_computer:'c'},...(['changed','lost'].includes(mode)?[]:[expect.objectContaining({expected_owner:"a",expected_computer:"c",expect_empty:true,content:'# Fresh document\n\nWords'})])])
   expect(result.state).toBe(mode==='ok'?'saved':mode==='refused'?'invalid':mode==='conflict'?'conflict':mode==='changed'?'unavailable':'unknown')
   if(!['changed','lost'].includes(mode))expect(result.id).toBe('made')
 }
})

test('a failed verification after create retries only the first revision',async()=>{
 let creates=0,revisions=0,offline=true
 const run=writeDocument(async(url,init)=>{
   const path=new URL(String(url)).pathname
   if(path==='/auth/session')return Response.json({authenticated:true,user:{id:'a'}})
   if(path==='/api/compute/status')return Response.json({computers:[{computer_id:'c',current:true}]})
   if(path==='/api/texture/documents-scoped'){
     creates++
     return Response.json({owner_id:'a',doc_id:'made',title:'Notes'},{status:201})
   }
   if(path==='/api/texture/documents/made'){
     if(offline)return new Response(null,{status:503})
     return Response.json({doc_id:'made',title:'Notes',current_revision_id:revisions?'one':''})
   }
   if(path==='/api/texture/documents/made/revisions'){
     expect(JSON.parse(String(init?.body)).expect_empty).toBe(true)
     revisions++
     return Response.json({doc_id:'made',revision_id:'one'},{status:201})
   }
   if(path==='/api/texture/revisions/one')return Response.json({doc_id:'made',revision_id:'one',content:'Notes'})
   throw Error(path)
 },'https://choir.news')
 const partial=await run('a','c','','','','Notes')
 expect(partial).toMatchObject({id:'made',state:'unavailable'})
 expect(revisions).toBe(0)
 offline=false
 expect((await run('a','c',partial.id,'','','Notes')).state).toBe('saved')
 expect([creates,revisions]).toEqual([1,1])
})
