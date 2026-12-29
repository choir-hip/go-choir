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
