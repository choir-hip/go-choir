// Only the Web host can present a browser passkey. No root unwrapping is
// requested by this client. Keep the one-use cancellation offer in memory.
import {browserAccount} from './session'
let link:{kind:'recovery'|'email-link',token:string}|undefined
function readLink(){
  if(location.origin!=='https://choir.news')return
  const path=location.pathname.replace(/^\/exact3\//,'/').replace(/\/$/,'')
  if(path!=='/recover'&&path!=='/signin/email')return
  if(!location.hash)return
  const tokens=new URLSearchParams(location.hash.slice(1)).getAll('token')
  history.replaceState(history.state,'',location.pathname)
  const token=tokens.length===1?tokens[0]:''
  const recovery=path==='/recover'
  const valid=recovery?/^choir_rt_[A-Za-z0-9_-]{43}$/:/^choir_st_[A-Za-z0-9_-]{43}$/
  link={kind:recovery?'recovery':'email-link',token:valid.test(token)?token:''}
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
  const offer=link
  if(op!=='check')link=undefined
  const value=op==='verify-recovery'?(offer?.kind==='recovery'?offer.token:''):
    op==='email-link'?(offer?.kind==='email-link'?offer.token:''):email
  const result=await client(op,value,owner)
  if(result.state==='signed')link=undefined
  if(op==='check'&&result.state==='out'&&offer){
    if(!offer.token)return {state:'out',owner:'',message:'Open a fresh link from your email.'}
    return {state:offer.kind,owner:'',message:offer.kind==='recovery'?'Verify the recovery link from your email.':'Only sign in if you requested this link on a device you trust. It works once.'}
  }
  return result
}
export function browserOrigin(){return window.location.origin}
export const authFetch: typeof fetch = fetch
export async function nativePasskeyBegin(_mode:string,_code:string,_nonce:number){
  return {ok:false,options:'',message:''}
}
export async function nativePasskeyFinish(_mode:string,_credential:string){
  return {state:'unavailable',owner:'',message:'Use browser sign-in.'}
}
export async function nativeReviewerLogin(_username:string,_password:string){
  return {state:'unavailable',owner:'',message:'Use browser sign-in.'}
}

// Inputs collapse the document selection on focus. Keep only a reader
// selection from this press, and only until the focus action consumes it.
let pressedText=''
function readerSelection(){
  const selection=window.getSelection()
  if(!selection||selection.rangeCount!==1||selection.isCollapsed)return ''
  const node=selection.getRangeAt(0).commonAncestorContainer
  const parent=node instanceof Element?node:node.parentElement
  return parent?.closest('[data-testid="reader-page"]')&&!parent.closest('[inert]')?selection.toString():''
}
if(typeof window!=='undefined')window.addEventListener('pointerdown',event=>{
  pressedText=event.target instanceof Element&&event.target.closest('[data-testid="ask-draft"]')?readerSelection():''
},true)
export function selectedPassage(){
  const text=pressedText||readerSelection()
  pressedText=''
  return text
}
