// Browser microphone authority, stream lifetime and object URLs stay out of
// the shared document. Only an explicit reviewed publication calls fetch.
import {BOUNDS,mp4Seconds,multipart,parseTake} from '../AutoradioLab/takes-model.ts'
type Recording={key:string,stream?:MediaStream,recorder?:MediaRecorder,url:string,bytes?:Uint8Array,duration:number,submitted:boolean,timer?:number}
let current:Recording|undefined
// A resource may be re-evaluated before the UI observes focus loss.
// Consume each explicit Record press once, even if permission is pending.
let lastPress=0
function release(r:Recording){
 clearTimeout(r.timer)
 r.stream?.getTracks().forEach(track=>track.stop())
 if(r.url)URL.revokeObjectURL(r.url)
 r.bytes=undefined
 if(current===r)current=undefined
}
function reset(){if(current)release(current)}
window.addEventListener('pagehide',reset)
document.addEventListener('visibilitychange',()=>{if(document.hidden)reset()})

export async function capture(key:string){
 reset()
 const empty={key,state:'idle',url:''}
 if(!key)return empty
 const press=Number(/^record-([0-9]+)$/.exec(key)?.[1])
 if(!Number.isSafeInteger(press)||press<=lastPress)return {...empty,state:'interrupted'}
 lastPress=press
 if(!navigator.mediaDevices?.getUserMedia||typeof MediaRecorder==='undefined')return {...empty,state:'unsupported'}
 const mimeType=['audio/mp4;codecs=opus','audio/mp4'].find(t=>MediaRecorder.isTypeSupported(t))
 if(!mimeType)return {...empty,state:'unsupported'}
 const r:Recording={key,url:'',duration:0,submitted:false}
 current=r
 try{
   r.stream=await navigator.mediaDevices.getUserMedia({audio:true})
   if(current!==r||document.hidden){release(r);return empty}
   const recorder=r.recorder=new MediaRecorder(r.stream,{mimeType,audioBitsPerSecond:BOUNDS.bitRate})
   const data=await new Promise<Blob>((resolve,reject)=>{
     const chunks:Blob[]=[]
     recorder.ondataavailable=e=>chunks.push(e.data)
     recorder.onerror=()=>reject(Error('Interrupted'))
     recorder.onstop=()=>resolve(new Blob(chunks,{type:mimeType}))
     recorder.start()
     r.timer=window.setTimeout(()=>{if(recorder.state==='recording')recorder.stop()},(BOUNDS.maxSeconds-BOUNDS.stopEarly)*1000)
   })
   clearTimeout(r.timer)
   r.stream.getTracks().forEach(track=>track.stop())
   if(current!==r)return empty
   if(!data.size||data.size>BOUNDS.maxBytes)throw Error('Size')
   const bytes=new Uint8Array(await data.arrayBuffer())
   const duration=mp4Seconds(bytes)
   if(!duration||duration<BOUNDS.minSeconds||duration>BOUNDS.maxSeconds)throw Error('Duration')
   if(current!==r)return empty
   r.bytes=bytes
   r.duration=duration
   r.url=URL.createObjectURL(data)
   return {key,state:'review',url:r.url}
 }catch{
   release(r)
   return {...empty,state:r.stream?'invalid':'denied'}
 }
}
export async function recordOp(key:string,owner:string,op:string,text:string){
 const r=current
 if(!r||r.key!==key)return {state:'gone'}
 if(op==='stop'){
   if(r.recorder?.state==='recording')r.recorder.stop()
   else if(!r.recorder)release(r)
   return {state:'stopped'}
 }
 const words=text.trim()
 if(op!=='publish'||!owner||location.origin!=='https://choir.news'||r.submitted||!r.bytes||!words||new TextEncoder().encode(words).length>BOUNDS.maxTranscriptBytes)return {state:'invalid'}
 let sent=false
 try{
   const m=await multipart({audio:r.bytes,duration:r.duration,transcript:words,respondsTo:null},'take-'+crypto.randomUUID())
   if(current!==r||r.submitted||document.hidden)return {state:'gone'}
   sent=r.submitted=true
   const reply=await fetch('/api/platform/takes/scoped',{method:'POST',body:m.body as BodyInit,credentials:'include',redirect:'error',headers:{'Content-Type':m.contentType,'X-Choir-Expected-Owner':owner},signal:AbortSignal.timeout(30000)})
   if(reply.status===201&&parseTake(await reply.json())){release(r);return {state:'published'}}
   if(reply.status>=400&&reply.status<500&&reply.status!==408){r.submitted=false;return {state:'refused'}}
 }catch{}
 return {state:sent?'unknown':'invalid'}
}
