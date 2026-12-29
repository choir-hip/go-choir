import {test,expect} from 'bun:test'
import {mailWrite} from './mail-write.ts'
const pending='draft_pending_owner_approval'
function fixture(mode=''){
 const calls:string[]=[]
 const record={id:'d',status:pending,version_hash:'v',from_address:'alias@example.invalid',to_addresses:['to@example.invalid'],subject:'Hello',text_body:'Body',reply_to_message_id:'original'}
 const run=mailWrite(async(url,init)=>{
  const path=new URL(String(url)).pathname
  if(path==='/auth/session')return Response.json({authenticated:true,user:{id:mode==='owner'?'other':'o'}})
  if(path==='/api/compute/status')return Response.json({computers:[{computer_id:mode==='computer'?'other':'c',current:true}]})
  expect(new Headers(init?.headers).get('X-Choir-Computer')).toBe('c')
  if(path==='/api/email/aliases')return Response.json({aliases:[{address:record.from_address}]})
  if(path==='/api/email/drafts/d')return Response.json({...record,id:mode==='wrong'?'wrong':'d',version_hash:mode==='version'?'other':'v'})
  calls.push(path)
  expect(init?.method).toBe('POST')
  if(mode==='lost')throw Error()
  if(path==='/api/email/drafts'){
   expect(JSON.parse(String(init?.body))).toMatchObject({reply_to_message_id:'original',to_addresses:record.to_addresses,source_ref:'original',text_body:'Body'})
   return Response.json(record,{status:201})
  }
  if(path==='/api/email/drafts/d/approval-email')return Response.json({status:'sent',review_url:'sensitive'},{status:202})
  throw Error()
 },'https://choir.news')
 return {calls,run:(id='',to='to@example.invalid')=>run('o','c',id,id?'v':'',to,'Hello','Body','original')}
}
test('save and request approval are separate actions and no token enters state',async()=>{
 const {run,calls}=fixture()
 expect(await run()).toEqual({state:'saved',id:'d',version:'v'})
 expect(calls).toEqual(['/api/email/drafts'])
 expect(await run('d')).toEqual({state:'requested',id:'d',version:'v'})
 expect(calls).toEqual(['/api/email/drafts','/api/email/drafts/d/approval-email'])
})
test('owner mismatch, invalid address, stale approval and lost writes never dispatch a second time',async()=>{
 for(const mode of ['owner','computer','invalid','version','wrong','lost']){
  const {run,calls}=fixture(mode)
  const result=await run(['wrong','version'].includes(mode)?'d':'',mode==='invalid'?'x':'to@example.invalid')
  expect(['requested','saved']).not.toContain(result.state)
  expect(calls.length).toBe(mode==='lost'?1:0)
 }
})

import {stageMail} from './mail-write.ts'
test('attachment staging validates scope, actual response, size and count before binding',async()=>{
 for(const mode of ['ok','cancel','large','total','count','owner','wrong','lost']){
  let posts=0
  const run=stageMail(async(url,init)=>{
   const path=new URL(String(url)).pathname
   if(path==='/auth/session')return Response.json({authenticated:true,user:{id:mode==='owner'?'other':'o'}})
   if(path==='/api/compute/status')return Response.json({computers:[{computer_id:'c',current:true}]})
   expect(path).toBe('/api/email/attachments')
   posts++
   expect(new Headers(init?.headers).get('X-Choir-Filename')).toBe('note.txt')
   expect(init?.method).toBe('POST')
   if(mode==='lost')throw Error()
   return Response.json({status:'staged',id:'a',filename:'note.txt',size_bytes:mode==='wrong'?2:1,sha256:'a'.repeat(64)},{status:201})
  },'https://choir.news')
  const file=mode==='cancel'?null:new File([mode==='large'?new Uint8Array(16<<20):'a'],'note.txt')
  const result=await run('o','c',mode==='count'?10:0,mode==='total'?25<<20:0,file)
  expect(result.id).toBe(mode==='ok'?'a':'')
  expect(posts).toBe(['ok','lost','wrong'].includes(mode)?1:0)
 }
})
