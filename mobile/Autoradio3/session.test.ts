// A stale or transient session must never enable an account write. A second
// account appearing during a passkey prompt must prevent finish. No retries
// of the finish request, even on a lost answer. Never expose a credential.
import {test,expect} from 'bun:test'
import {browserAccount} from './session.ts'
const signed={authenticated:true,user:{id:'person',email:'person@example.invalid'}}
const out={authenticated:false}
function setup(sessions:unknown[]){
 const calls:string[]=[]
 const client=browserAccount('https://choir.news',async(url,init)=>{
   const path=new URL(String(url)).pathname
   calls.push(path)
   expect(init?.signal).toBeInstanceOf(AbortSignal)
   expect(init?.credentials).toBe('include')
   expect(init?.redirect).toBe('manual')
   if(path==='/auth/session')return Response.json(sessions.shift()??{})
   if(path==='/auth/login/begin')return Response.json({publicKey:{challenge:'fixture'}})
   if(path==='/auth/login/finish')throw Error('lost answer')
   return Response.json({})
 },async()=>({id:'assertion'}))
 return {calls,client}
}
test('finish reconciles a lost reply using the authoritative cookie session',async()=>{
 const {calls,client}=setup([out,out,signed])
 const result=await client('login','person@example.invalid','')
 expect(result.state).toBe('signed')
 expect(calls.filter(s=>s.endsWith('finish'))).toHaveLength(1)
 expect(JSON.stringify(result)).not.toContain('assertion')
})
test('malformed session and concurrent account change stop sign-in',async()=>{
 for(const sessions of [[{}],[out,signed]]){
   const {client,calls}=setup(sessions)
   const result=await client('login','person@example.invalid','')
   expect(result.state).not.toBe('signed')
   expect(calls).not.toContain('/auth/login/finish')
 }
})
test('logout requires same owner and confirmed signed-out readback',async()=>{
 const stale=setup([signed])
 expect((await stale.client('logout','','other')).state).not.toBe('out')
 expect(stale.calls).not.toContain('/auth/logout')
 const ok=setup([signed,out])
 expect((await ok.client('logout','','person')).state).toBe('out')
 expect(ok.calls).toEqual(['/auth/session','/auth/logout','/auth/session'])
})
test('an unrelated browser origin never gets the account ceremony',async()=>{
 const client=browserAccount('https://other.invalid',async()=>{throw Error('unexpected request')},async()=>({}))
 expect((await client('check','','')).state).toBe('unavailable')
})
