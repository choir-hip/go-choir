// Never PUT to a supplied name. Reject changed scopes, unsafe paths,
// oversize and cancelled picks. Show a failed final move without retry.
import {expect,test} from 'bun:test'
import {upload} from './upload.ts'
function fixture(status=200,current='c'){
 const calls:string[]=[]
 const send=upload(async(url,init)=>{
   const path=decodeURIComponent(new URL(String(url)).pathname)
   if(path==='/auth/session')return Response.json({authenticated:true,user:{id:'a'}})
   if(path==='/api/compute/status')return Response.json({computers:[{computer_id:current,current:true}]})
   calls.push(init?.method+' '+path)
   expect(new Headers(init?.headers).get('X-Choir-Computer')).toBe('c')
   expect(init?.redirect).toBe('error')
   if(init?.method==='GET')return Response.json([{name:'Note.md'}])
   if(init?.method==='PUT')return Response.json({status:'updated'})
   if(init?.method==='PATCH'){
     expect(JSON.parse(String(init.body)).move_to).toBe('/Notes/Note 2.md')
     return Response.json({status:'moved'},{status})
   }
   throw Error()
 },'https://choir.news')
 return {calls,send}
}
test('choose a free name and install without replacement',async()=>{
 for(const code of [200,409]){
   const {calls,send}=fixture(code)
   const result=await send('a','c','Files','/Notes',new File(['Hello'],'Note.md'))
   expect(result.state).toBe(code===200?'done':'check')
   expect(calls.length).toBe(3)
   expect(calls[1]).toMatch(/^PUT \/api\/files\/Notes\/upload-[\da-f-]+\.part$/)
   expect(calls[2]).toBe(calls[1].replace('PUT','PATCH'))
 }
})
test('no file request after cancellation, directory escape, wrong computer or unsupported import',async()=>{
 for(const [current,area,path,file] of [['c','Files','/',null],['c','Files','/../',new File(['a'],'x')],['other','Files','/',new File(['a'],'x')],['c','Imported documents','/Imported documents',new File(['a'],'x.exe')]] as const){
  const {calls,send}=fixture(200,current)
  expect((await send('a','c',area,path,file)).state).not.toBe('done')
  expect(calls).toEqual([])
 }
})
