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
     if(path==='/api/texture/documents'){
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
   if(path==='/api/texture/revisions/'+head)return Response.json({doc_id:'d',revision_id:head,content:head==='old'?'Before':mode==='wrong'?'Other':'After',parent_revision_id:head==='new'?'old':''})
   throw Error(path)
 },'https://choir.news')
 return {run,posts}
}
test('explicit save carries the frozen base and lifecycle and reads the result back',async()=>{
 for(const mode of ['','lost']){
   const {run,posts}=setup(mode)
   expect((await run('a','c','d','old','Title','After')).state).toBe('saved')
   expect(posts).toHaveLength(1)
   expect(posts[0]).toMatchObject({parent_revision_id:'old',expected_lifecycle_version:6,content:'After'})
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
   expect(posts).toEqual([{title:'Title'}])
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
