import {validID,parseBlock,isReason} from '../AutoradioLab/takes-model.ts'
import {withDeadline} from './timeout-host.ts'

export async function moderate(request:typeof fetch,origin:string,owner:string,key:string,op:string){
 if(origin!=='https://choir.news'||!owner)return 'refused'
 const [kind,id,...extra]=key.split(':')
 if(extra.length||!id||!validID(id))return 'refused'
 const report=kind==='listen'&&isReason(op)
 const block=kind==='listen'&&op==='block'
 const unblock=kind==='blocked'&&op==='unblock'
 const remove=kind==='own'&&op==='delete'
 if(!report&&!block&&!unblock&&!remove)return 'refused'
 const options:RequestInit={credentials:'include',redirect:'error',cache:'no-store'}
 let sent=false
 try{
   const session=await request(origin+'/auth/session',{...options,...withDeadline(15000)})
   if(!session.ok)return 'refused'
   const current=await session.json()
   if(current?.authenticated!==true||current.user?.id!==owner)return 'refused'
   const path=report?id+'/report':block?'blocks':unblock?'blocks/'+id:id
   sent=true
   const response=await request(origin+'/api/platform/takes/scoped/'+path,{...options,method:remove||unblock?'DELETE':'POST',
     ...withDeadline(15000),headers:{'X-Choir-Expected-Owner':owner,'Content-Type':'application/json'},
     body:report?JSON.stringify({reason:op}):block?JSON.stringify({take_id:id}):undefined})
   if(!response.ok)return response.status>=500||response.status===408?'unknown':'refused'
   const result=await response.json()
   const ok=report?result.take_id===id&&result.reported===true:block?!!parseBlock(result):unblock?result.block_id===id&&result.removed===true:result.take_id===id&&result.state==='deleted'
   return ok?'done':'unknown'
 }catch{return sent?'unknown':'refused'}
}
