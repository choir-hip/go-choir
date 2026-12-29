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

test('login strips extension material and a deletion offer is explicit, private and single use',async()=>{
 let cancelled=0
 let posted:unknown
 const client=browserAccount('https://choir.news',async(url,init)=>{
   const path=new URL(String(url)).pathname
   if(path==='/auth/session')return Response.json(cancelled?signed:out)
   if(path==='/auth/login/begin')return Response.json({publicKey:{challenge:'fixture'}})
   if(path==='/auth/login/finish'){
     posted=JSON.parse(String(init?.body))
     return Response.json({error:'account_deletion_pending',cancel_token:'fixture-token',purge_after:'2027-01-02T01:02:03Z'},{status:403})
   }
   if(path==='/auth/account/delete/cancel'){
     expect(JSON.parse(String(init?.body))).toEqual({cancel_token:'fixture-token'})
     cancelled++
     return Response.json({ok:true})
   }
   throw Error('unexpected request')
 },async()=>({id:'fixture',type:'public-key',rawId:'fixture',response:{signature:'signed'},clientExtensionResults:{prf:{results:{first:'private'}}}}))
 const offer=await client('login','person@example.invalid','')
 expect(posted).toEqual({id:'fixture',type:'public-key',rawId:'fixture',response:{signature:'signed'}})
 expect(offer.state).toBe('deleting')
 expect(JSON.stringify(offer)).not.toContain('fixture-token')
 expect(cancelled).toBe(0)
 expect((await client('cancel','','')).state).toBe('signed')
 await client('cancel','','')
 expect(cancelled).toBe(1)
})
test('unproved address and busy server have distinct guidance',async()=>{
 for(const [status,message] of [[403,/verified/],[429,/later|wait|again/i]] as const){
  const client=browserAccount('https://choir.news',async url=>{
   if(String(url).endsWith('/session'))return Response.json(out)
   if(String(url).endsWith('/begin'))return Response.json({publicKey:{}})
   return Response.json({code:'address_unproved'},{status})
  },async()=>({id:'fixture'}))
  expect((await client('login','person@example.invalid','')).message).toMatch(message)
 }
})

test('switch refusal signs out locally and allows a fresh ceremony',async()=>{
 const {client}=setup([{...out,reason:'account_switched'}])
 expect((await client('check','','')).state).toBe('out')
})
test('deletion can be retried after an outage, but never after expiry or purge',async()=>{
 for(const status of [0,429,500,502,503,504,400,409]){
  let tries=0
  const client=browserAccount('https://choir.news',async url=>{
    if(String(url).endsWith('/session'))return Response.json(out)
    if(String(url).endsWith('/begin'))return Response.json({publicKey:{}})
    if(String(url).endsWith('/finish'))return Response.json({error:'account_deletion_pending',cancel_token:'offer'},{status:403})
    tries++
    if(!status)throw Error('offline')
    return Response.json({},{status})
  },async()=>({id:'fixture'}))
  await client('login','person@example.invalid','')
  const result=await client('cancel','','')
  if(status===409)expect(result.message).toContain('cannot be cancelled')
  if(status===400)expect(result.message).toContain('expired')
  await client('cancel','','')
  expect(tries).toBe(status===400||status===409?1:2)
 }
})

test('member switch and logout handoff reconcile only the chosen owner, never retry',async()=>{
 const roster=[{user_id:'a',email:'a@example.invalid',active:true,signed_in:true},{user_id:'b',email:'b@example.invalid',active:false,signed_in:true}]
 let current='a',target='b',loss=false
 const posts:string[]=[]
 const run=browserAccount('https://choir.news',async(url,opts)=>{
   const path=new URL(url).pathname
   if(path==='/auth/session')return Response.json(current?{authenticated:true,user:{id:current,email:current+'@example.invalid'}}:out)
   if(path==='/auth/accounts')return Response.json(roster.map(m=>({...m,active:m.user_id===(current||'b')})))
   posts.push(path)
   if(path==='/auth/logout'){current='';return Response.json({next_user_id:'b'})}
   expect(JSON.parse(String(opts?.body))).toEqual({user_id:'b'})
   current=target
   if(loss)throw Error('lost')
   return Response.json({})
 },async()=>null)
 expect((await run('switch','b','old')).state).toBe('changed')
 expect((await run('switch','unknown','a')).state).toBe('changed')
 roster[1].signed_in=false
 expect((await run('switch','b','a')).state).toBe('changed')
 roster[1].signed_in=true
 expect(posts).toHaveLength(0)
 loss=true
 expect((await run('switch','b','a')).owner).toBe('b')
 expect(posts).toEqual(['/auth/accounts/switch'])
 current='a';loss=false;target='other'
 expect((await run('switch','b','a')).state).toBe('changed')
 current='a';target='b'
 expect((await run('logout','','a')).owner).toBe('b')
 expect(posts.slice(2)).toEqual(['/auth/logout','/auth/accounts/switch'])
})
test('registration binds the address, spends the attempt once and refuses owner drift',async()=>{
 const calls:string[]=[]
 let active=false,drift=false,binding=''
 const run=browserAccount('https://choir.news',async(url,init)=>{
   const p=new URL(url).pathname
   if(p==='/auth/session')return Response.json(active?signed:out)
   const body=JSON.parse(String(init?.body))
   calls.push(p)
   if(p==='/auth/register/mail'){
     binding=body.binding
     return Response.json({attempt_id:'attempt'})
   }
   if(p==='/auth/register/begin'){
     expect(body).toEqual({attempt_id:'attempt',binding,email:signed.user.email,code:'12345678'})
     active=drift
     return Response.json({publicKey:{}})
   }
   expect(p).toBe('/auth/register/finish')
   expect(Object.keys(body).sort()).toEqual(['id','rawId','response','type'])
   active=true
   throw Error('lost')
 },async()=>null,async()=>({id:'key',rawId:'key',type:'public-key',response:{},clientExtensionResults:{secret:'omit'}}))
 const code=()=>run('register','12345678','')
 expect((await run('mail',signed.user.email,'')).state).toBe('code')
 expect(binding).toMatch(/^[a-zA-Z0-9_-]{32,}$/)
 expect((await code()).owner).toBe('person')
 active=false
 expect((await code()).state).not.toBe('signed')
 drift=true
 await run('mail',signed.user.email,'')
 expect((await run('register','12','')).state).toBe('code')
 expect((await code()).state).toBe('changed')
 expect(calls.filter(p=>p.endsWith('/finish'))).toHaveLength(1)
 expect(calls.filter(p=>p.endsWith('/begin'))).toHaveLength(2)
})
test('visibility retains the code challenge, cancel forgets it and recovery requires confirmation',async()=>{
 let verified=0,created=0,mailed=0
 const run=browserAccount('https://choir.news',async url=>{
   switch(new URL(url).pathname){
     case '/auth/session':return Response.json(out)
     case '/auth/register/mail':return Response.json({attempt_id:'attempt'})
     case '/auth/recovery/request':mailed++;return Response.json({ok:true})
     case '/auth/recovery/verify':verified++;return Response.json({publicKey:{user:{name:'a@example.invalid'}}})
   }
   throw Error('Unexpected call')
 },async()=>null,async()=>{created++})
 await run('mail','a@example.invalid','')
 expect((await run('check','','')).state).toBe('code')
 expect((await run('cancel-code','','')).state).toBe('out')
 expect((await run('check','','')).state).toBe('out')
 expect(mailed).toBe(0)
 await run('recover','a@example.invalid','')
 expect(mailed).toBe(1)
 expect((await run('verify-recovery','fixture','')).state).toBe('replace-key')
 expect(verified).toBe(1)
 expect((await run('check','','')).state).toBe('replace-key')
 await run('cancel-code','','')
 expect((await run('replace-key','','')).state).toBe('out')
 expect(created).toBe(0)
})

test('email sign-in needs an explicit request, signed-out preflight and matching session readback',async()=>{
 const token='choir_st_'+'q'.repeat(43)
 for(const mode of ['ok','signed','wrong','bad','lost','expired','disabled']){
  let posts=0
  const run=browserAccount('https://choir.news',async(url,init)=>{
    if(String(url).endsWith('/auth/session'))return Response.json(mode==='signed'||posts?signed:out)
    expect(new URL(String(url)).pathname).toBe('/auth/email/verify')
    expect(init?.method).toBe('POST')
    expect(init?.credentials).toBe('include')
    expect(init?.redirect).toBe('manual')
    expect(JSON.parse(String(init?.body))).toEqual({token})
    posts++
    if(mode==='lost')throw Error('lost')
    if(mode==='expired'||mode==='disabled')return Response.json({},{status:mode==='expired'?400:403})
    return Response.json({ok:true,user:{...signed.user,id:mode==='wrong'?'other':signed.user.id}})
  },async()=>{throw Error('no passkey')})
  await run('check','','')
  expect(posts).toBe(0)
  const outcome=await run('email-link',mode==='bad'?token.slice(1):token,'')
  expect(outcome.state==='signed').toBe(mode==='ok')
  expect(JSON.stringify(outcome)).not.toContain(token)
  expect(posts).toBe(mode==='signed'||mode==='bad'?0:1)
 }
})

test('deletion needs the same active member before and after a fresh assertion and never replays',async()=>{
 for(const mode of ['ok','initial','options','assertion','cancel','lost','reviewer','unknown','email','refusal']){
  let reads=0,starts=0,proofs=0,finishes=0
  const client=browserAccount('https://choir.news',async(url,init)=>{
   const path=new URL(String(url)).pathname
   if(path==='/auth/session'){
    reads++
    if(mode==='unknown'&&reads===3)return new Response(null,{status:503})
    if(finishes&&mode==='ok')return Response.json(out)
    const other=mode==='initial'||mode==='options'&&reads===2||mode==='assertion'&&reads===3
    return Response.json({authenticated:true,user:{...signed.user,id:other?'away':'person',reviewer:mode==='reviewer'}})
   }
   if(path.endsWith('/delete/begin')){
    starts++
    return Response.json({publicKey:{challenge:'test'}})
   }
   if(path.endsWith('/delete/finish')){
    finishes++
    expect(JSON.parse(String(init?.body))).toEqual({type:'public-key',id:'test',rawId:'test',response:{}})
    if(mode==='lost')throw Error('lost')
    if(mode==='refusal')return new Response(null,{status:403})
    return Response.json({ok:true,job_id:'one',purge_after:'2027-01-02T12:00:00Z'})
   }
   throw Error(path)
  },async()=>{
   proofs++
   if(mode==='cancel')throw new DOMException('Cancelled','NotAllowedError')
   return {type:'public-key',id:'test',rawId:'test',response:{},clientExtensionResults:{}}
  })
  const reply=await client('delete',mode==='email'?'other@example.invalid':signed.user.email,'person')
  expect(starts).toBe(['initial','reviewer','email'].includes(mode)?0:1)
  expect(proofs).toBe(['initial','options','reviewer','email'].includes(mode)?0:1)
  expect(finishes).toBe(['ok','lost','refusal'].includes(mode)?1:0)
  if(mode==='ok')expect(reply.message).toContain('2027-01-02')
  if(mode==='lost')expect(reply.state).toBe('unavailable')
  await client('check','','')
  expect(finishes).toBeLessThanOrEqual(1)
 }
})
