import {createCeremony,sendRegisterCode,getCeremony,postPublic,ceremonyMessage,CEREMONY_TIMEOUT_MS,refusal,CeremonyError} from '../AutoradioLab/passkey-ceremony.ts'
import {withDeadline} from './timeout-host.ts'

export type AccountResult={state:string,owner:string,message:string}
const result=(state:string,message:string,owner=''):AccountResult=>({state,owner,message})
const unknown=()=>result('unavailable','Could not confirm this browser’s account. Check again before continuing.')
const changed=()=>result('changed','The account changed. Check the current account before continuing.')

export async function members(origin:string,request:typeof fetch){
  if(origin!=='https://choir.news')throw Error('Browser session required')
  const response=await request(origin+'/auth/accounts',{credentials:'include',cache:'no-store',redirect:'manual',...withDeadline(8000)})
  if(response.status!==200)throw Error('Accounts unavailable')
  const data=await response.json()
  const seen=new Set<string>()
  if(!Array.isArray(data))throw Error('Invalid list')
  const rows:{id:string,email:string,active:boolean}[]=[]
  for(const entry of data){
    if(entry?.signed_in!==true)continue
    const {user_id:id,email,active}=entry
    if(typeof id!=='string'||!id.trim()||typeof email!=='string'||!email.trim()||typeof active!=='boolean'||seen.has(id))throw Error('Invalid member')
    seen.add(id)
    rows.push({id,email,active})
  }
  if(rows.filter(m=>m.active).length>1)throw Error('Ambiguous membership')
  return rows
}

export function browserAccount(origin:string,request:typeof fetch,assertion:(options:unknown)=>Promise<unknown>,create?:(options:unknown)=>Promise<unknown>){
  let recovered:{address:string,options:unknown}|undefined
  let attempt:{email:string,attemptId:string,binding:string}|undefined
  let offer:{token:string,email:string}|undefined
  const timed=(url:RequestInfo|URL,init?:RequestInit)=>request(url,{...init,...withDeadline(init?.method==='POST'?CEREMONY_TIMEOUT_MS:8000)})
  const env={origin,cookies:true,fetch:timed as typeof fetch,passkeys:{get:({publicKey}:{publicKey:unknown})=>assertion(publicKey),create:async({publicKey}:{publicKey:unknown})=>{if(!create)throw Error('Unsupported');return create(publicKey)}}}
  async function session(){
    try{
      const response=await timed(origin+'/auth/session',{credentials:'include',redirect:'manual',cache:'no-store',headers:{accept:'application/json'}})
      if(response.status===401||response.status===403)return {state:'out'} as const
      if(response.status!==200)return null
      const body=await response.json()
      if(body?.authenticated===false)return {state:'out'} as const
      if(body?.authenticated!==true||typeof body.user?.id!=='string'||!body.user.id.trim()||typeof body.user.email!=='string')return null
      return {state:'signed',owner:body.user.id,email:body.user.email,reviewer:body.user.reviewer===true} as const
    }catch{return null}
  }
  return async function account(op:string,email:string,owner:string):Promise<AccountResult>{
    if(origin!=='https://choir.news')return unknown()
    const retry=()=>result('deleting','Choir could not confirm cancellation. Check your connection and try again.')
    const purging=()=>result('out','Removal has begun and cannot be cancelled.')
    const before=await session()
    if(!before)return offer&&op==='cancel'?retry():unknown()
    const out=result('out','Sign in with your Choir passkey.')
    const previous=offer
    offer=undefined
    if(op==='cancel'){
      if(!previous||before.state!=='out')return changed()
      let accepted=false
      try{
        const reply=await postPublic(env,'/auth/account/delete/cancel',{cancel_token:previous.token})
        accepted=reply.status===200
        if(reply.status===409)return purging()
        if(reply.status===400)return result('out','The offer expired. Sign in again to check this account.')
      }catch{/* Transport failure does not establish that the offer was spent. */}
      const after=await session()
      if(after?.state!=='signed'){
        if(accepted)return unknown()
        offer=previous
        return retry()
      }
      return after.email.toLowerCase()===previous.email.toLowerCase()?result('signed','Signed in to Choir',after.owner):changed()
    }
    if(before.state==='signed'||op!=='register'&&op!=='check')attempt=undefined
    if(before.state==='signed'||op!=='replace-key'&&op!=='check')recovered=undefined
    if(op==='cancel-code')return before.state==='signed'?changed():out
    if(op==='check'&&attempt)return result('code','Enter the eight-digit code sent to '+attempt.email+'.')
    if(op==='check'&&recovered)return result('replace-key','Create a passkey for '+recovered.address+'?')
    if(op==='email-link'){
      if(before.state!=='out'||owner)return changed()
      if(!/^choir_st_[A-Za-z0-9_-]{43}$/.test(email))return result('out','Open a fresh sign-in link from your email.')
      try{
        const res=await postPublic(env,'/auth/email/verify',{token:email})
        if(res.status===400)return result('out','This link has expired or was already used. Request a new one.')
        if(res.status===403)return result('out','Email sign-in is unavailable for this account.')
        const body=res.body as {ok?:boolean,user?:{id?:string}}
        if(res.status!==200||body?.ok!==true||!body.user?.id)return unknown()
        const after=await session()
        if(!after)return unknown()
        return after.state==='signed'&&after.owner===body.user.id?result('signed','Signed in to Choir',after.owner):changed()
      }catch{return unknown()}
    }
    if(op==='verify-recovery'){
      if(before.state!=='out'||owner||!email)return changed()
      try{
        const res=await postPublic(env,'/auth/recovery/verify',{token:email})
        const options=(res.body as {publicKey?:{user?:{name?:unknown}}}|null)?.publicKey
        const address=options?.user?.name
        if(res.status!==200||typeof address!=='string'||!address.trim())return result('out','This recovery link could not be verified. Request a new link.')
        recovered={address,options}
        return result('replace-key','Create a passkey for '+address+'?')
      }catch{return result('out','Could not verify recovery. Request a new link.')}
    }
    if(op==='mail'||op==='recover'){
      if(before.state!=='out'||owner)return changed()
      const address=email.trim()
      if(!/^[^@\s]+@[^@\s]+$/.test(address))return result('out','Enter your email address.')
      try{
        if(op==='recover'){
          const res=await postPublic(env,'/auth/recovery/request',{email:address})
          if(res.status<200||res.status>=300)throw refusal(res)
          return result('out','If this address has an account, check your email for a recovery link.')
        }
        const binding=Array.from(crypto.getRandomValues(new Uint8Array(32)),b=>b.toString(16).padStart(2,'0')).join('')
        const attemptId=await sendRegisterCode(env,address,binding)
        attempt={email:address,attemptId,binding}
        return result('code','Enter the eight-digit code we emailed you. Existing accounts receive a recovery link instead.')
      }catch(e){return result('out',ceremonyMessage(e,'create',true))}
    }
    if(op==='register'||op==='replace-key'){
      if(before.state!=='out'||owner)return changed()
      const recovery=recovered
      if(op==='replace-key'&&!recovery)return result('out','Request a new link.')
      if(!recovery&&!attempt)return result('out','Request a new code.')
      if(!recovery&&!/^\d{8}$/.test(email.trim()))return result('code','Enter all eight digits.')
      const address=recovery?.address??attempt!.email
      const held=attempt
      attempt=undefined
      recovered=undefined
      try{
        const credential=recovery?await env.passkeys.create({publicKey:recovery.options}):await createCeremony(env,address,{attemptId:held!.attemptId,binding:held!.binding,code:email.trim()})
        const confirmed=await session()
        if(!confirmed)return unknown()
        if(confirmed.state!=='out')return changed()
        const {id,rawId,type,response}=credential as Record<string,unknown>
        const reply=await postPublic(env,'/auth/register/finish',{id,rawId,type,response}).catch(()=>null)
        if(reply&&reply.status>=400&&reply.status<500)return result('out',ceremonyMessage(refusal(reply),'create',true))
        const after=await session()
        if(after?.state!=='signed')return unknown()
        return after.email.toLowerCase()===address.toLowerCase()?result('signed','Signed in to Choir',after.owner):changed()
      }catch(e){return result('out',ceremonyMessage(e,'create',true)+(recovery?' Request a new link to try again.':' Request a new code to try again.'))}
    }
    if(op==='check')return before.state==='signed'?result('signed','Signed in to Choir',before.owner):out
    async function switchTo(id:string,expected:string){
      if(!id||id===expected)return changed()
      const list=await members(origin,request).catch(()=>null)
      if(!list)return unknown()
      if(!list.some(m=>m.id===id)||list.find(m=>m.active)?.id!==(expected||id))return changed()
      try{await postPublic(env,'/auth/accounts/switch',{user_id:id})}catch{/* Read back once. */}
      const after=await session()
      if(!after)return unknown()
      return after.state==='signed'&&after.owner===id?result('signed','Signed in to Choir',id):changed()
    }
    if(op==='delete'){
      if(!owner||!email||before.state!=='signed'||before.owner!==owner||before.email!==email)return changed()
      if(before.reviewer)return result('signed','The App Review account cannot be deleted. Use a personal account to try deletion.',owner)
      const uncertain=()=>result('unavailable','Deletion could not be confirmed. Check the account. If signed out, sign in with your passkey to check for a scheduled deletion.')
      const same=(s:Awaited<ReturnType<typeof session>>)=>s?.state==='signed'&&!s.reviewer&&s.owner===owner&&s.email===email
      let credential:unknown
      try{
        const begin=await postPublic(env,'/auth/account/delete/begin',{})
        const options=(begin.body as {publicKey?:unknown}|null)?.publicKey
        if(begin.status!==200||!options||typeof options!=='object')return result('unavailable','Could not start deletion. Check your account and passkey.')
        const challenged=await session()
        if(!challenged)return unknown()
        if(!same(challenged))return changed()
        credential=await assertion(options)
      }catch{
        return result('unavailable','Passkey confirmation did not complete. No deletion was submitted.')
      }
      const confirmed=await session()
      if(!confirmed)return unknown()
      if(!same(confirmed))return changed()
      const {id,rawId,type,response}=(credential||{}) as Record<string,unknown>
      if(!id||!rawId||type!=='public-key'||!response)return unknown()
      try{
        const finish=await postPublic(env,'/auth/account/delete/finish',{id,rawId,type,response})
        const receipt=finish.body as {ok?:unknown,job_id?:unknown,purge_after?:unknown}|null
        if(finish.status!==200||receipt?.ok!==true||typeof receipt.job_id!=='string'||!receipt.job_id||typeof receipt.purge_after!=='string'||!Number.isFinite(Date.parse(receipt.purge_after)))return uncertain()
        if((await session())?.state!=='out')return uncertain()
        return result('out','Deletion scheduled. Removal starts no earlier than '+new Date(receipt.purge_after).toISOString().slice(0,16).replace('T',' ')+' UTC. Sign in with your passkey before removal begins to cancel.')
      }catch{return uncertain()}
    }
    if(op==='switch'){
      if(!owner||before.state!=='signed'||before.owner!==owner)return changed()
      return switchTo(email,owner)
    }
    if(op==='logout'){
      if(before.state==='out')return out
      if(!owner||before.owner!==owner)return changed()
      let next=''
      try{
        const reply=await postPublic(env,'/auth/logout',{})
        const target=(reply.body as {next_user_id?:unknown}|null)?.next_user_id
        if(reply.status===200&&typeof target==='string'&&target!==owner)next=target
      }catch{/* A reply can be lost. Check the browser again. */}
      const after=await session()
      if(after?.state!=='out')return unknown()
      return next?switchTo(next,''):out
    }
    if(op!=='login'||before.state!=='out'||owner)return changed()
    email=email.trim()
    if(!email)return result('out','Enter your email address.')
    try{
      const credential=await getCeremony(env,'/auth/login/begin',{email})
      const confirmed=await session()
      if(!confirmed)return unknown()
      if(confirmed.state!=='out')return changed()
      try{
        // The normal assertion endpoint needs no client extension outputs.
        const {id,rawId,type,response}=credential as Record<string,unknown>
        const finish=await postPublic(env,'/auth/login/finish',{id,rawId,type,response})
        const body=finish.body as Record<string,unknown>|null
        if(finish.status===403&&body?.error==='account_deletion_purging')return purging()
        if(finish.status===403&&body?.error==='account_deletion_pending'){
          if(typeof body.cancel_token!=='string'||!body.cancel_token)return result('out','This account is pending deletion. Sign in again to check its status.')
          offer={token:body.cancel_token,email}
          const date=typeof body.purge_after==='string'?body.purge_after.match(/^\d{4}-\d{2}-\d{2}/)?.[0]:''
          return result('deleting','This account is scheduled for deletion'+(date?' on '+date:'')+'. Cancel deletion to keep it and sign in.')
        }
        if(finish.status!==200)return result('out',ceremonyMessage(refusal(finish),'signin',true))
      }catch{/* Read once instead of resending a credential. */}
      const after=await session()
      if(after?.state!=='signed')return unknown()
      return after.email.toLowerCase()===email.toLowerCase()?result('signed','Signed in to Choir',after.owner):changed()
    }catch(e){return result('out',e instanceof CeremonyError&&e.kind==='cancelled'?'No passkey was used. Try again or recover your account.':ceremonyMessage(e,'signin',true))}
  }
}
