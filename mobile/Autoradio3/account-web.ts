// Only the Web host can present a browser passkey. No root unwrapping is
// requested by this client. Keep the one-use cancellation offer in memory.
import {browserAccount} from './session'
let client:ReturnType<typeof browserAccount>|undefined
export async function webAccount(op:string,email:string,owner:string){
  if(!client)client=browserAccount(window.location.origin,fetch,async options=>{
    if(typeof PublicKeyCredential==='undefined'||!PublicKeyCredential.parseRequestOptionsFromJSON||!PublicKeyCredential.prototype.toJSON)throw new DOMException('Unavailable','NotSupportedError')
    const publicKey=PublicKeyCredential.parseRequestOptionsFromJSON({...options as PublicKeyCredentialRequestOptionsJSON,extensions:undefined})
    const credential=await navigator.credentials.get({publicKey})
    if(!(credential instanceof PublicKeyCredential))throw new DOMException('Cancelled','NotAllowedError')
    return credential.toJSON()
  })
  return client(op,email,owner)
}
