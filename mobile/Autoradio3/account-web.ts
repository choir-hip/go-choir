// Only the Web host can present a browser passkey. No root unwrapping is
// requested by this client. Keep the one-use cancellation offer in memory.
import {browserAccount} from './session'
let recovery=''
function readLink(){
  if(location.origin!=='https://choir.news'||!/^\/(exact3\/)?recover\/?$/.test(location.pathname)||!location.hash)return
  const token=new URLSearchParams(location.hash.slice(1)).get('token')||''
  history.replaceState(history.state,'',location.pathname)
  recovery=/^choir_rt_[A-Za-z0-9_-]{43}$/.test(token)?token:''
}
let client:ReturnType<typeof browserAccount>|undefined
export async function webAccount(op:string,email:string,owner:string){
  // A local public-only build has no Choir cookie authority.
  if(op==='check'&&['localhost','127.0.0.1'].includes(window.location.hostname))return {state:'out',owner:'',message:'Sign in on choir.news.'}
  if(!client)client=browserAccount(window.location.origin,fetch,async options=>{
    if(typeof PublicKeyCredential==='undefined'||!PublicKeyCredential.parseRequestOptionsFromJSON||!PublicKeyCredential.prototype.toJSON)throw new DOMException('Unavailable','NotSupportedError')
    const publicKey=PublicKeyCredential.parseRequestOptionsFromJSON({...options as PublicKeyCredentialRequestOptionsJSON,extensions:undefined})
    const credential=await navigator.credentials.get({publicKey})
    if(!(credential instanceof PublicKeyCredential))throw new DOMException('Cancelled','NotAllowedError')
    return credential.toJSON()
  },async options=>{
    if(typeof PublicKeyCredential==='undefined'||!PublicKeyCredential.parseCreationOptionsFromJSON||!PublicKeyCredential.prototype.toJSON)throw new DOMException('Unavailable','NotSupportedError')
    const publicKey=PublicKeyCredential.parseCreationOptionsFromJSON({...options as PublicKeyCredentialCreationOptionsJSON,extensions:undefined})
    const credential=await navigator.credentials.create({publicKey})
    if(!(credential instanceof PublicKeyCredential))throw new DOMException('Cancelled','NotAllowedError')
    return credential.toJSON()
  })
  readLink()
  const token=recovery
  if(op!=='check')recovery=''
  const result=await client(op,op==='verify-recovery'?token:email,owner)
  if(result.state==='signed')recovery=''
  if(op==='check'&&result.state==='out'&&recovery)return {state:'recovery',owner:'',message:'Verify the recovery link from your email.'}
  return result
}
export function browserOrigin(){return window.location.origin}
