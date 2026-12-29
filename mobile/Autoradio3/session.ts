import {getCeremony,postPublic,ceremonyMessage,CEREMONY_TIMEOUT_MS,refusal,CeremonyError} from '../AutoradioLab/passkey-ceremony.ts'

export type AccountResult={state:string,owner:string,message:string}
const result=(state:string,message:string,owner=''):AccountResult=>({state,owner,message})
const unknown=()=>result('unavailable','Could not confirm this browser’s account. Check again before continuing.')
const changed=()=>result('changed','The account changed. Check the current account before continuing.')

export function browserAccount(origin:string,request:typeof fetch,assertion:(options:unknown)=>Promise<unknown>){
  let offer:{token:string,email:string}|undefined
  const timed=(url:RequestInfo|URL,init?:RequestInit)=>request(url,{...init,signal:AbortSignal.timeout(init?.method==='POST'?CEREMONY_TIMEOUT_MS:8000)})
  const env={origin,cookies:true,fetch:timed as typeof fetch,passkeys:{get:({publicKey}:{publicKey:unknown})=>assertion(publicKey),create:async()=>{throw Error('Registration requires a separate ceremony')}}}
  async function session(){
    try{
      const response=await timed(origin+'/auth/session',{credentials:'include',redirect:'manual',cache:'no-store',headers:{accept:'application/json'}})
      if(response.status===401||response.status===403)return {state:'out'} as const
      if(response.status!==200)return null
      const body=await response.json()
      if(body?.authenticated===false)return {state:'out'} as const
      if(body?.authenticated!==true||typeof body.user?.id!=='string'||!body.user.id.trim()||typeof body.user.email!=='string')return null
      return {state:'signed',owner:body.user.id,email:body.user.email} as const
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
      try{
        const reply=await postPublic(env,'/auth/account/delete/cancel',{cancel_token:previous.token})
        if(reply.status===409)return purging()
        if(reply.status===400)return result('out','The offer expired. Sign in again to check this account.')
        if(reply.status===503||reply.status===0){offer=previous;return retry()}
        if(reply.status!==200)return unknown()
      }catch{
        const verified=await session()
        if(verified?.state==='signed')return verified.email.toLowerCase()===previous.email.toLowerCase()?result('signed','Signed in to Choir',verified.owner):changed()
        offer=previous
        return retry()
      }
      const after=await session()
      if(after?.state!=='signed')return unknown()
      return after.email.toLowerCase()===previous.email.toLowerCase()?result('signed','Signed in to Choir',after.owner):changed()
    }
    if(op==='check')return before.state==='signed'?result('signed','Signed in to Choir',before.owner):out
    if(op==='logout'){
      if(before.state==='out')return out
      if(!owner||before.owner!==owner)return changed()
      try{await postPublic(env,'/auth/logout',{})}catch{/* A reply can be lost. Check the browser again. */}
      return (await session())?.state==='out'?out:unknown()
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
