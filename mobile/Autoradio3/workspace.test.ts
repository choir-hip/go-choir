// Reject traversal, mismatched records and changed scope. A missing response
// cannot be an empty directory. Show only the selected revision/message.
import {test,expect} from 'bun:test'
import {workspace} from './workspace.ts'
function fixture(routes:Record<string,unknown>,change=false){
 let seen=0
 const reads:string[]=[]
 const run=workspace(async(url,init)=>{
   const path=String(url).slice('https://choir.news'.length)
   reads.push(path)
   expect(init?.credentials).toBe('include')
   expect(init?.redirect).toBe('error')
   if(path==='/auth/session')return Response.json({authenticated:true,user:{id:change&&++seen>1?'other':'a'}})
   if(path==='/api/compute/status')return Response.json({computers:[{computer_id:'c',current:true}]})
   expect(new Headers(init?.headers).get('X-Choir-Computer')).toBe('c')
   const body=routes[path]
   if(body instanceof Response)return body
   if(!body)throw Error('unexpected request')
   return Response.json(body)
 })
 return {run,reads}
}
test('folders and text paths remain inside Files and encode names once',async()=>{
 const {run}=fixture({'/api/files':[{type:'file',name:'A #.md',size:18},{type:'directory',name:'Z'}],'/api/files/A%20%23.md?disposition=inline':new Response('# Hello')})
 const list=await run('a','','Files','')
 expect(list.rows.map(r=>r.title)).toEqual(['Z','A #.md'])
 expect((await run('a','c','Files',list.rows[1].key)).body).toBe('# Hello')
 for(const path of ['file:/../x','folder:/../../','file://untrusted','file:/a/./b'])await expect(run('a','c','Files',path)).rejects.toThrow()
})
test('wrong scope, malformed list or oversized bytes never reveal a body',async()=>{
 const routes={'/api/files':{},'/api/files/a.md?disposition=inline':new Response('short',{headers:{'content-length':'5000001'}})}
 for(const key of ['','file:/a.md'])await expect(fixture(routes).run('a','c','Files',key)).rejects.toThrow()
 await expect(fixture({'/api/files':[]},true).run('a','c','Files','')).rejects.toThrow()
 const {run,reads}=fixture({})
 await expect(run('a','other','Files','')).rejects.toThrow()
 expect(reads).not.toContain('/api/files')
})
test('notebook reads only the matched document and head revision',async()=>{
 const routes={'/api/texture/edition':{found:true,doc_id:'n'},'/api/texture/documents/n':{document:{doc_id:'n',current_revision_id:'r'}},'/api/texture/revisions/r':{revision:{doc_id:'n',revision_id:'r',content:'# Notes'}}}
 expect((await fixture(routes).run('a','','My notebook','')).body).toBe('# Notes')
 routes['/api/texture/revisions/r'].revision.doc_id='other'
 await expect(fixture(routes).run('a','','My notebook','')).rejects.toThrow()
})
test('mail rejects a mismatched id and never presents raw HTML',async()=>{
 const detail={message:{id:'m',subject:'News'},text_body:'Hello',html_body:'<script>bad()</script>'}
 const {run}=fixture({'/api/email/messages/m':detail})
 expect((await run('a','c','Mail','message:m')).body).toBe('Hello')
 detail.message.id='other'
 await expect(run('a','c','Mail','message:m')).rejects.toThrow()
})
