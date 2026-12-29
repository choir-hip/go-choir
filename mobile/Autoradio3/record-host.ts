// Recording requires a microphone host. The Web stage supplies record-web.
export async function capture(key:string){return {key,state:'unsupported',url:''}}
export async function recordOp(key:string,owner:string,op:string,text:string){return {state:'unsupported'}}
