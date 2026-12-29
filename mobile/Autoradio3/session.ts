import {getCeremony,postPublic,ceremonyMessage,CEREMONY_TIMEOUT_MS} from '../AutoradioLab/passkey-ceremony.ts'

export type AccountResult={state:string,owner:string,message:string}
const result=(state:string,message:string,owner=''):AccountResult=>({state,owner,message})
const unknown=()=>result('unavailable','Could not confirm this browser’s account. Check again before continuing.')
const changed=()=>result('changed','The account changed. Check the current account before continuing.')

export function browserAccount(origin:string,request:typeof fetch,assertion:(options:unknown)=>Promise<unknown>){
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
    const before=await session()
    if(!before)return unknown()
    const out=result('out','Sign in with your Choir passkey.')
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
      if((await session())?.state!=='out')return changed()
      try{
        const finish=await postPublic(env,'/auth/login/finish',credential)
        if(finish.status!==200)return result('out','Sign-in was refused. Check the account and try again.')
      }catch{/* Read once instead of resending a credential. */}
      const after=await session()
      if(after?.state!=='signed')return unknown()
      return after.email.toLowerCase()===email.toLowerCase()?result('signed','Signed in to Choir',after.owner):changed()
    }catch(e){return result('out',ceremonyMessage(e,'signin',true))}
  }
}

// WebAuthn's browser JSON conversion only touches the current assertion.
// Cookies stay HttpOnly. No credential enters Exact state or application storage.
export async function webAccount(op:string,email:string,owner:string):Promise<AccountResult>{
  if(typeof window==='undefined')return unknown()
  return browserAccount(window.location.origin,fetch,async options=>{
    const publicKey=PublicKeyCredential.parseRequestOptionsFromJSON(options as PublicKeyCredentialRequestOptionsJSON)
    const credential=await navigator.credentials.get({publicKey})
    if(!(credential instanceof PublicKeyCredential))throw Error('No passkey')
    return credential.toJSON()
  })(op,email,owner)
}
