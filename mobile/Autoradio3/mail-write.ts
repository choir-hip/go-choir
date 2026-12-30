import {workspace,segment} from './workspace.ts'
import {withDeadline} from './timeout-host.ts'
import {problem,recipients,parseDraft} from '../AutoradioLab/mail-model.ts'

// Never call /send. A separate explicit request asks the account owner
// to review a particular saved draft through the existing email channel.
export function mailWrite(request:typeof fetch,origin:string){
 return async(owner:string,computer:string,id:string,version:string,to:string,subject:string,text:string,reply:string,files:MailFile[]=[])=>{
  const result=(state:string)=>({state,id,version})
  const verify=()=>workspace(request,origin)(owner,computer,'scope','')
  let attempted=false
  async function call(path:string,body?:object){
   const post=body!==undefined
   if(post)attempted=true
   return request(origin+'/api/email/'+path,{method:post?'POST':'GET',body:post?JSON.stringify(body):undefined,
    credentials:'include',redirect:'error',cache:'no-store',...withDeadline(20000),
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
   if(new Set(files.map(a=>a.id)).size!==files.length||files.length>10||files.reduce((sum,a)=>sum+a.size,0)>(25<<20))return result('invalid')
   const data={attachment_ids:files.map(a=>a.id),from_address:from,to_addresses:dest,subject:subject.trim()||'(no subject)',text_body:text.trim(),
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
     JSON.stringify(draft.to)!==JSON.stringify(dest)||row.cc_addresses?.length||row.bcc_addresses?.length||row.html_body||
     (row.attachments??[]).length!==files.length||files.some((file,i)=>{
       const bound=row.attachments[+i]
       return bound.id!==file.id||bound.filename!==file.filename||bound.size_bytes!==file.size||bound.sha256!==file.hash
     }))return result('unknown')
   return {state:'saved',id:draft.id,version:created.version_hash}
  }catch{return result(attempted?'unknown':'unavailable')}
 }
}

export type MailFile={id:string,filename:string,size:number,hash:string}
export function stageMail(request:typeof fetch,origin:string){
 return async(owner:string,computer:string,count:number,total:number,file:File|null)=>{
  const empty=(state:string)=>({state,id:'',filename:'',size:0,hash:''})
  if(!file)return empty('cancelled')
  const name=file.name
  if(!/^[ -~]{1,255}$/.test(name)||name!==name.trim()||/[\\/]/.test(name)||name==='.'||name==='..')return empty('name')
  if(!file.size||file.size>15<<20||count>=10||total+file.size>25<<20)return empty('size')
  const verify=()=>workspace(request,origin)(owner,computer,'scope','')
  try{
   await verify()
   const response=await request(origin+'/api/email/attachments',{method:'POST',body:file,
    headers:{'X-Choir-Computer':computer,'X-Choir-Filename':name,'Content-Type':file.type||'application/octet-stream'},
    credentials:'include',redirect:'error',cache:'no-store',...withDeadline(120000)})
   if(response.status!==201)return empty('error')
   const row=await response.json()
   if(row.status!=='staged'||typeof row.id!=='string'||!row.id.trim()||row.filename!==name||
     row.size_bytes!==file.size||typeof row.sha256!=='string'||!/^[a-f0-9]{64}$/.test(row.sha256))return empty('error')
   await verify()
   return {state:'staged',id:row.id,filename:name,size:file.size,hash:row.sha256}
  }catch{return empty('error')}
 }
}
