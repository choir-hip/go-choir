import {test,expect} from 'bun:test'
import {computerPage,computerAction} from './computer.ts'
const origin='https://choir.news'
function fixture(){
 const state={owner:'a',id:'c',update:'build',canWake:true,run:'stopped',outcome:'deferred',post:201,bad:false}
 const posts:{path:string,body:any}[]=[]
 const request=async(url:any,init?:RequestInit)=>{
   const path=new URL(url).pathname
   expect(init?.credentials).toBe('include')
   expect(init?.redirect).toBe('error')
   if(path==='/auth/session')return Response.json({authenticated:true,user:{id:state.owner}})
   if(path==='/api/compute/status')return Response.json({computers:[{kind:'interactive',computer_id:state.id,current:true,desktop_id:'primary',state:state.run}],capabilities:{wake_current_computer:state.canWake}})
   expect(new Headers(init?.headers).get('X-Choir-Computer')).toBe('c')
   if(init?.method==='POST'){
     posts.push({path,body:JSON.parse(String(init.body))})
     if(!state.post)throw Error('lost')
     return Response.json({ok:true,outcome:state.outcome},{status:state.post})
   }
   if(path==='/api/computers/c/lifecycle/status')return Response.json({computer_id:state.bad?'other':'c',state:state.run})
   if(path==='/api/computers/c/update')return Response.json({computer_id:'c',update_available:state.update?{target:state.update}:null})
   throw Error('unexpected')
 }
 const act=(op:string)=>computerAction(request,origin,'a','c',op)
 return {state,posts,request,act}
}
test('current status is read-only, identity checked and scoped',async()=>{
 const {state,request,posts,act}=fixture()
 expect((await computerPage(request,origin,'a','c')).wake).toBe(true)
 expect(posts).toHaveLength(0)
 state.bad=true
 await expect(computerPage(request,origin,'a','c')).rejects.toThrow()
 expect((await act('wake')).state).toBe('refused')
 state.bad=false
 state.canWake=false
 expect((await act('wake')).state).toBe('refused')
 state.update=''
 expect((await act('update')).state).toBe('refused')
 state.owner='b'
 expect((await act('wake')).state).toBe('refused')
 state.owner='a';state.id='d'
 expect((await act('update')).state).toBe('refused')
 expect(posts).toHaveLength(0)
})
test('wake, busy and lost update replies do not replay',async()=>{
 const {state,posts,act}=fixture()
 state.post=202
 expect((await act('wake')).state).toBe('requested')
 expect(posts[0]).toEqual({path:'/api/compute/recovery',body:{action:'wake_verified_computer',expected_owner:'a',expected_computer:'c',desktop_id:'primary'}})
 state.run='active';state.post=409
 expect((await act('update')).state).toBe('busy')
 expect(posts[1].path).toBe('/api/computers/c/lifecycle/update')
 expect(posts[1].body.idempotency_key).toBeTruthy()
 state.post=0
 expect((await act('update')).state).toBe('unknown')
 expect(posts).toHaveLength(3)
})
test('recoverable states and planned update outcomes',async()=>{
 const {state,act,request}=fixture()
 for(state.run of ['hibernated','degraded','failed']){
   const view=await computerPage(request,origin,'a','c')
   expect(view.wake).toBe(true)
   expect(view.detail).not.toContain('Up to date')
 }
 state.run='active'
 expect((await act('update')).state).toBe('requested')
 state.post=200;state.outcome='current'
 expect((await act('update')).state).toBe('current')
 state.post=409;state.outcome='skipped'
 expect((await act('update')).state).toBe('refused')
})
