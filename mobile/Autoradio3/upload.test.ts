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
test('a missing import folder is created only at its root, scope drift before move leaves a visible check state',async()=>{
 let present=false,staged=false
 const methods:string[]=[]
 const send=upload(async(url,init)=>{
  const path=new URL(String(url)).pathname
  if(path==='/auth/session')return Response.json({authenticated:true,user:{id:'a'}})
  if(path==='/api/compute/status')return Response.json({computers:[{computer_id:staged?'different':'c',current:true}]})
  methods.push(init!.method!)
  if(init!.method==='GET')return Response.json([],{status:present?200:404})
  if(init!.method==='POST'){present=true;return Response.json({status:'created'},{status:201})}
  if(init!.method==='PUT'){staged=true;return Response.json({status:'updated'})}
  throw Error()
 },'https://choir.news')
 const file=new File(['Note'],'Note.md')
 expect((await send('a','c','Imported documents','/Imported documents/Missing',file)).state).toBe('failed')
 expect((await send('a','c','Imported documents','/Imported documents',file)).state).toBe('check')
 expect(methods).toEqual(['GET','GET','POST','GET','PUT'])
})

import {downloadOriginal} from './upload.ts'
test('only complete original file downloads reach the host for the same account',async()=>{
 for(const mode of ['ok','directory','scope','partial','escape','foreign','declared','streamed']){
  let checks=0,reads=0
  const request=async(url:string,init:RequestInit)=>{
    expect(init.redirect).toBe('error')
    if(url.endsWith('/auth/session'))return Response.json({authenticated:true,user:{id:++checks===2&&mode==='scope'?'someone':'a'}})
    if(url.endsWith('/api/compute/status'))return Response.json({computers:[{computer_id:'c',current:true}]})
    reads++
    expect(url).toBe('https://choir.news/api/files/Imported%20documents/T%23.pdf')
    expect(new Headers(init.headers).get('X-Choir-Computer')).toBe('c')
    if(mode==='declared'||mode==='streamed')return new Response(mode==='declared'?'small':new Uint8Array(32_000_001),{headers:{'content-disposition':'attachment; filename="T#.pdf"',...(mode==='declared'?{'content-length':'32000001'}:{})}})
    return mode==='directory'?Response.json([]):new Response('PDF',{status:mode==='partial'?206:200,headers:{'content-disposition':'attachment; filename="other.pdf"'}})
  }
  const run=()=>downloadOriginal(request,mode==='foreign'?'https://example.invalid':'https://choir.news','a','c','Imported documents',mode==='escape'?'file:/Other.pdf':'file:/Imported documents/T#.pdf')
  if(mode==='ok'){
    const file=await run()
    expect(file.name).toBe('T#.pdf')
    expect(new TextDecoder().decode(file.bytes)).toBe('PDF')
  }else await expect(run()).rejects.toThrow()
  expect(reads).toBe(['escape','foreign'].includes(mode)?0:1)
 }
})

import {pdfBytes} from './upload.ts'
test('original page view requires a PDF header and PDF file name',()=>{
 const pdf=new TextEncoder().encode('%PDF-1.4\n')
 expect(pdfBytes({name:'notes.PDF',bytes:pdf})).toBe(pdf)
 expect(()=>pdfBytes({name:'other.html',bytes:pdf})).toThrow()
 expect(()=>pdfBytes({name:'bad.pdf',bytes:new TextEncoder().encode('<html>')})).toThrow()
})

import {pictureMime} from './upload.ts'
test('preview only known raster signatures under matching names',()=>{
 const bytes=Uint8Array.of(137,80,78,71,13,10,26,10)
 expect(pictureMime({name:'diagram.PNG',bytes})).toBe('image/png')
 for(const name of ['wrong.jpg','vector.svg','data.html'])
  expect(()=>pictureMime({name,bytes})).toThrow()
 expect(()=>pictureMime({name:'diagram.png',bytes:new TextEncoder().encode('<svg></svg>')})).toThrow()
})

import {mediaMime} from './upload.ts'
test('media previews select only supported media containers',()=>{
 expect(mediaMime('clip.MOV')).toBe('video/quicktime')
 expect(mediaMime('clip.WAV')).toBe('audio/wav')
 expect(mediaMime('Demo.aac')).toBe('audio/aac')
 expect(mediaMime('Demo.flac')).toBe('audio/flac')
 for(const name of ['movie.mov.html','html','file.svg','file.pdf','x.m3u8','unknown'])expect(mediaMime(name)).toBe('')
})
