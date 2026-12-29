import {workspace,segment} from './workspace.ts'
import {problem,recipients,parseDraft} from '../AutoradioLab/mail-model.ts'

// Never call /send. A separate explicit request asks the account owner
// to review a particular saved draft through the existing email channel.
export function mailWrite(request:typeof fetch,origin:string){
 return async(owner:string,computer:string,id:string,version:string,to:string,subject:string,text:string,reply:string)=>{
  const result=(state:string)=>({state,id,version})
  const verify=()=>workspace(request,origin)(owner,computer,'scope','')
  let attempted=false
  async function call(path:string,body?:object){
   const post=body!==undefined
   if(post)attempted=true
   return request(origin+'/api/email/'+path,{method:post?'POST':'GET',body:post?JSON.stringify(body):undefined,
    credentials:'include',redirect:'error',cache:'no-store',signal:AbortSignal.timeout(20000),
    headers:{'X-Choir-Computer':computer,'Content-Type':'application/json'}})
  }
  async function read(path:string){
   const response=await call(path)
   if(response.status!==200)throw Error()
   return response.json()
  }
  if(!computer||!owner||!id&&(problem(to,text)||/[\r\n]/.test(to+subject)||subject.length>998||text.length>200000))return result('invalid')
  try{
   await verify()
   if(id){
    const path='drafts/'+segment(id)
    const row=await read(path)
    if(!version||row?.id!==id||row.version_hash!==version||row.status!=='draft_pending_owner_approval')return result('changed')
    await verify()
    const response=await call(path+'/approval-email',{})
    if(response.status===202&&(await response.json())?.status==='sent'){
      await verify()
      return result('requested')
    }
    return result(response.status>=400&&response.status<500?'refused':'unknown')
   }
   const from=(await read('aliases'))?.aliases?.[0]?.address
   if(typeof from!=='string'||!from)return result('alias')
   const dest=recipients(to)
   const data={from_address:from,to_addresses:dest,subject:subject.trim()||'(no subject)',text_body:text.trim(),
     ...(reply?{reply_to_message_id:reply,source_kind:'mail',source_ref:reply}:{})}
   await verify()
   const response=await call('drafts',data)
   if(response.status!==201)return result(response.status>=400&&response.status<500?'refused':'unknown')
   const created=await response.json()
   if(typeof created?.id!=='string'||!created.id||typeof created.version_hash!=='string'||!created.version_hash)return result('unknown')
   const row=await read('drafts/'+segment(created.id))
   const draft=parseDraft(row)
   await verify()
   if(draft.id!==created.id||row.version_hash!==created.version_hash||draft.status!=='draft_pending_owner_approval'||
     draft.text!==data.text_body||draft.subject!==data.subject||draft.from!==from||draft.replyToMessageID!==reply||
     JSON.stringify(draft.to)!==JSON.stringify(dest)||row.cc_addresses?.length||row.bcc_addresses?.length||row.attachments?.length||row.html_body)return result('unknown')
   return {state:'saved',id:draft.id,version:created.version_hash}
  }catch{return result(attempted?'unknown':'unavailable')}
 }
}
