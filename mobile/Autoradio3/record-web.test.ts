import {test,expect} from 'bun:test'
test('an interrupted visit cannot acquire the microphone a second time',async()=>{
 const old=new Map<string,PropertyDescriptor|undefined>()
 let requests=0
 const fake=(key:string,value:unknown)=>{
   old.set(key,Object.getOwnPropertyDescriptor(globalThis,key))
   Object.defineProperty(globalThis,key,{value,configurable:true})
 }
 try{
   fake('window',{addEventListener(){}})
   fake('document',{addEventListener(){},hidden:false})
   fake('MediaRecorder',{isTypeSupported:()=>true})
   fake('navigator',{mediaDevices:{getUserMedia:async()=>{requests++;throw Error('denied')}}})
   const {capture}=await import('./record-web.ts')
   expect((await capture('record-1')).state).toBe('denied')
   await capture('')
   expect((await capture('record-1')).state).toBe('interrupted')
   expect(requests).toBe(1)
   await capture('record-2')
   expect(requests).toBe(2)
 }finally{
   for(const [key,desc] of old)if(desc)Object.defineProperty(globalThis,key,desc);else Reflect.deleteProperty(globalThis,key)
 }
})
