import {test,expect} from 'bun:test'
import {moderate} from './listener.ts'
test('report only from matching account, scoped once even on loss',async()=>{
 const posts:any[]=[]
 let owner='other',lost=false
 const run=(op:string)=>moderate(async(url,init)=>{
   if(String(url).endsWith('/auth/session'))return Response.json({authenticated:true,user:{id:owner}})
   posts.push({url,owner:new Headers(init?.headers).get('X-Choir-Expected-Owner'),body:JSON.parse(String(init?.body))})
   if(lost)throw Error('lost')
   return Response.json({reported:true,take_id:'a'})
 },'https://choir.news','first','listen:a',op)
 expect(await run('spam')).toBe('refused')
 owner='first'
 expect(await run('unblock')).toBe('refused')
 expect(await run('spam')).toBe('done')
 expect(posts).toEqual([{url:'https://choir.news/api/platform/takes/scoped/a/report',owner:'first',body:{reason:'spam'}}])
 lost=true
 expect(await run('spam')).toBe('unknown')
 expect(posts).toHaveLength(2)
})
