import {workspace} from './workspace.ts'
import {withDeadline} from './timeout-host.ts'
export async function packageChange(request:typeof fetch,origin:string,owner:string,computer:string,key:string,op:string){
 let sent=false
 try{
   if(!computer||!key||!['install','update','uninstall'].includes(op)||/[\\/\0]/.test(computer)||computer==='.'||computer==='..')return 'refused'
   const page=await workspace(request,origin)(owner,computer,'Library',key)
   if(page.rows.length!==1||page.rows[0].key!==op)return 'refused'
   const release_id=JSON.parse(key)[3]
   sent=true
   const reply=await request(origin+'/api/computers/'+encodeURIComponent(computer)+'/packages/installs',{method:'POST',credentials:'include',redirect:'error',
     ...withDeadline(30000),headers:{'X-Choir-Computer':computer,'Content-Type':'application/json'},body:JSON.stringify({release_id,action:op==='uninstall'?'uninstall':'install'})})
   if(reply.status===202)return 'review'
   if(reply.status===200||reply.status===201)return 'requested'
   if(reply.status>=400&&reply.status<500&&reply.status!==408)return 'refused'
 }catch{}
 return sent?'unknown':'refused'
}
