// Reject traversal, mismatched records and changed scope. A missing response
// cannot be an empty directory. Show only the selected revision/message.
import {test,expect} from 'bun:test'
import {workspace} from './workspace.ts'
function fixture(routes:Record<string,unknown>,change=false,illustrate?:Parameters<typeof workspace>[2],original?:Parameters<typeof workspace>[3]){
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
 },'https://choir.news',illustrate,original)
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
test('thread membership follows Mail subject rules on the selected page and rejects a vanished thread',async()=>{
 const path='/api/email/messages?folder=inbox&limit=100&cursor=page%202'
 const messages=[{id:'a',subject:'Re: Hello'},{id:'b',subject:'Hello',snippet:'hidden reply',has_attachments:true},{id:'x',subject:''},{id:'y',subject:''}]
 const {run}=fixture({[path]:{messages,unread:17}})
 const page=await run('a','c','Mail','cursor:page 2')
 expect(page.unreadCount).toBe(17)
 expect(page.rows[0].terms).toContain('hidden reply')
 expect(page.rows[0].attached).toBe(true)
 expect(page.rows.length).toBe(3)
 expect(page.rows[0].detail).toContain('2 messages')
 const key=page.rows[0].key
 expect((await run('a','c','Mail',key)).rows.map(r=>r.key).sort()).toEqual(['message:a','message:b'])
 messages.splice(0,2)
 await expect(run('a','c','Mail',key)).rejects.toThrow()
})
test('HTML-only mail shows readable text without scripts, external content or markup',async()=>{
 const {run}=fixture({'/api/email/messages/h':{message:{id:'h'},html_body:'<p>Read me</p><script>bad()</script><img src="https://example.invalid/">'}})
 const page=await run('a','c','Mail','message:h')
 expect(page.body).toContain('Read me')
 expect(page.body).not.toMatch(/script|bad|example.invalid|<p>/)
})
test('only a missing Imports root is an empty folder',async()=>{
 const path='/api/files/Imported%20documents'
 const missing=()=>new Response(null,{status:404})
 expect((await fixture({[path]:missing()}).run('a','c','Imported documents','')).rows).toEqual([])
 await expect(fixture({[path+'/sub']:missing()}).run('a','c','Imported documents','folder:/Imported documents/sub')).rejects.toThrow()
 await expect(fixture({[path]:new Response(null,{status:503})}).run('a','c','Imported documents','')).rejects.toThrow()
})
test('a foreign browser origin cannot issue a workspace request',async()=>{
 let count=0
 await expect(workspace(async()=>{count++;throw Error()},'https://other.invalid')('a','','Files','')).rejects.toThrow()
 expect(count).toBe(0)
})
test('streaming past the file budget fails even without a length header',async()=>{
 const body=new ReadableStream({start(c){c.enqueue(new Uint8Array(3000000));c.enqueue(new Uint8Array(2000001));c.close()}})
 await expect(fixture({'/api/files/x.md?disposition=inline':new Response(body)}).run('a','c','Files','file:/x.md')).rejects.toThrow()
})
test('history follows the named parent, not the next version number or a new notebook edition',async()=>{
 const routes={
  '/api/texture/edition':{found:true,doc_id:'n'},
  '/api/texture/documents/n':{doc_id:'n',title:'Notes',current_revision_id:'r4'},
  '/api/texture/revisions/r4':{doc_id:'n',revision_id:'r4',version_number:4,parent_revision_id:'r2',content:'Today'},
  '/api/texture/revisions/r2':{doc_id:'n',revision_id:'r2',version_number:2,content:'Yesterday'}
 }
 const {run}=fixture(routes)
 const head=await run('a','c','My notebook','')
 expect(head.rows[0].title).toContain('Previous')
 routes['/api/texture/edition'].doc_id='other'
 const prior=await run('a','c','My notebook',head.rows[0].key)
 expect(prior.title).toContain('v2')
 expect(prior.body).toBe('Yesterday')
 expect(prior.rows).toEqual([])
 routes['/api/texture/revisions/r2'].revision_id='r3'
 await expect(run('a','c','My notebook',head.rows[0].key)).rejects.toThrow()
})
test('flat owner document responses hide archived rows on list and direct reads',async()=>{
 const archived={doc_id:'a',current_revision_id:'ar',archived_at:'2026-12-29T04:49:00Z'}
 const {run,reads}=fixture({'/api/texture/documents?limit=500':{documents:[archived,{doc_id:'b',title:'Current'}]},'/api/texture/documents/a':archived})
 expect((await run('a','c','Textures','')).rows.map(r=>r.key)).toEqual(['doc:b'])
 await expect(run('a','c','Textures','doc:a')).rejects.toThrow()
 expect(reads).not.toContain('/api/texture/revisions/ar')
})
test('Markdown preview keeps literal source, code and tables and emits only safe HTTPS references',async()=>{
 const source='# Title\n\n- Milk\n\n> Quoted\n\n```\n# literal\n```\n\nA|B\n---|---\n1|2\n\n[Site](https://example.org/story) [Unsafe](javascript:foo) [Login](https://user@example.org)'
 const {run}=fixture({'/api/files/a.md?disposition=inline':new Response(source)})
 const page=await run('a','c','Files','file:/a.md')
 expect(page.body).toBe(source)
 expect(page.preview.map(b=>b.kind)).toEqual(['h','li','quote','code','table','p'])
 expect(page.preview[3].text).toBe('# literal')
 expect(page.preview[4].text).toContain('1')
 const runs=page.preview.at(-1)?.runs??[]
 expect(runs.filter(r=>r.href).map(r=>r.href)).toEqual(['https://example.org/story'])
 expect(runs.map(r=>r.text).join('')).toBe(page.preview.at(-1)?.text)
})
test('chat follows the returned after cursor and refuses a mismatched thread',async()=>{
 const target={kind:'desk',slug:'autoradio'}
 const row={thread_id:'one',target,role:'user',text:'A question',turn_id:'u'}
 const routes={'/api/chat/threads?limit=20':{threads:[],next:'opaque token'},'/api/chat/threads?limit=20&after=opaque%20token':{threads:[{thread_id:'one',target,title:'Earlier'}]},'/api/chat/threads/one':{thread_id:'one',target,rows:[row],truncated:true}}
 const {run}=fixture(routes)
 const first=await run('a','c','Chat','')
 const second=await run('a','c','Chat',first.more)
 const selected=await run('a','c','Chat',second.rows[0].key)
 expect(selected.body).toContain('A question')
 expect(selected.body).toContain('older')
 expect(selected.thread).toBe('one')
 row.thread_id='two'
 await expect(run('a','c','Chat',second.rows[0].key)).rejects.toThrow()
})

import {openCopy} from './workspace.ts'
test('extract a Texture only on request, validate path, scope, and revision on every read',async()=>{
 for(const mode of ['ok','changed','mismatch','missing','empty','unsafe','lost','owner']){
  let posts=0
  const request=async(url:any,init:any)=>{
   const path=new URL(String(url)).pathname
   if(path==='/auth/session')return Response.json({authenticated:true,user:{id:'a'}})
   if(path==='/api/compute/status')return Response.json({computers:[{computer_id:mode==='changed'&&posts?'b':'c',current:true}]})
   if(path==='/api/texture/files/open-scoped'){
    expect(init.method).toBe('POST')
    expect(init.headers['X-Choir-Computer']).toBe('c')
    posts++
    if(mode==='lost')throw Error()
    expect(JSON.parse(init.body)).toEqual({expected_owner:'a',expected_computer:'c',source_path:'Imported documents/Book.pdf',title:'Book.pdf',initial_content:''})
    return Response.json({doc_id:'d',current_revision_id:mode==='missing'?'':'r'},{status:201})
   }
   if(path==='/api/texture/documents/d')return Response.json({doc_id:'d',title:'Book',current_revision_id:'later'})
   if(path==='/api/texture/revisions/r')return Response.json({doc_id:mode==='mismatch'?'other':'d',revision_id:'r',content:mode==='empty'?'':'Extracted'})
   throw Error(path)
  }
  const key='file:/Imported documents/'+(mode==='unsafe'?'../':'')+'Book.pdf'
  const load=workspace(request as any,'https://choir.news')
  if(mode!=='unsafe')await load('a','c','Imported documents',key)
  expect(posts).toBe(0)
  const copy=await openCopy(request as any,'https://choir.news')(mode==='owner'?'other':'a','c','Imported documents',key)
  expect(posts).toBe(['unsafe','owner'].includes(mode)?0:1)
  if(['missing','changed','unsafe','empty','mismatch','owner','lost'].includes(mode)){expect(copy.id).toBe('');continue}
  const read=load('a','c','Imported documents',copy.id)
  expect((await read).body).toBe('Extracted')
  expect(posts).toBe(1)
 }
})
test('quarantined, outbound without recipients and missing sender cannot seed Reply',async()=>{
 for(const message of [{trust_status:'quarantined',from_address:'sender@example.invalid'},{direction:'outbound',from_address:'me@example.invalid'},{}]){
  const load=workspace(async(url)=>{
   const path=new URL(String(url)).pathname
   if(path==='/auth/session')return Response.json({authenticated:true,user:{id:'a'}})
   if(path==='/api/compute/status')return Response.json({computers:[{computer_id:'c',current:true}]})
   return Response.json({message:{id:'m',...message},text_body:'Body'})
  },'https://choir.news')
  expect((await load('a','c','Mail','message:m')).reply).toBe('')
 }
})

test('inbound attachments show safe names without fetching the outbound route',async()=>{
 const {run}=fixture({'/api/email/messages/m':{message:{id:'m'},text_body:'Read',attachments:[{id:'x',filename:'report.pdf',size_bytes:12}]}})
 expect((await run('a','c','Mail','message:m')).body).toContain('report.pdf')
})
test('Activity reads scoped pages and keeps repeated subjects distinct without marking seen',async()=>{
 const path='/api/changelog?minor=1&limit=50'
 const event=(seq:number,subject:object)=>({inbox_seq:seq,changelog:{kind:'revision_committed',summary:'Saved note',subject}})
 const events=[event(5,{doc_id:'d'}),event(4,{doc_id:'d'}),event(3,{route_path:'https://example.invalid'}),event(2,{route_path:'/pub/texture/東京-1/v2'}),event(1,{route_path:'/pub/texture/v2'})]
 const routes={[path]:{events,next_before:2},[path+'&before=2']:{events:[]},
 '/api/texture/documents/d':{doc_id:'d',current_revision_id:'r'},'/api/texture/revisions/r':{doc_id:'d',revision_id:'r',content:'Hello'}}
 const {run,reads}=fixture(routes)
 const page=await run('a','c','Activity','')
 expect(page.rows[0].title).toBe('Saved note')
 expect(new Set(page.rows.map(row=>row.key)).size).toBe(5)
 expect(page.rows[4].key).toEndWith('/pub/texture/v2')
 expect(page.rows[2].key).toStartWith('note:')
 expect(page.rows[3].key).toEndWith('/pub/texture/東京-1/v2')
 expect((await run('a','c','Activity',page.rows[0].key)).body).toBe('Hello')
 expect((await run('a','c','Activity',page.more)).rows).toEqual([])
 expect(reads).toContain(path+'&before=2')
 expect(reads.some(p=>p.includes('/seen'))).toBe(false)
 for(const bad of [{}, {[path]:{}}, {[path]:{events:[null]}}])
   await expect(fixture(bad).run('a','c','Activity','')).rejects.toThrow()
 await expect(fixture(routes,true).run('a','c','Activity','')).rejects.toThrow()
})
test('expanded Chat shows history up to the current prompt and refuses unknown boundaries',async()=>{
 const target={kind:'desk',slug:'autoradio'}
 const prompt={thread_id:'one',target,role:'user',text:'First',turn_id:'u'}
 const rows=[prompt,{...prompt,role:'desk',turn_id:'u.r',text:'Answer'}, {...prompt,text:'Second',turn_id:'v'}]
 const {run}=fixture({'/api/chat/threads/one':{thread_id:'one',target,rows}})
 const prior=await run('a','c','Chat','prior:v:one')
 expect(prior.preview.map(p=>[p.kind,p.text])).toEqual([['user','First'],['desk','Answer']])
 expect(prior.body).toContain('First')
 expect(prior.body).toContain('Answer')
 expect(prior.body).not.toContain('Second')
 await expect(run('a','c','Chat','prior:missing:one')).rejects.toThrow()
 target.slug='other'
 await expect(run('a','c','Chat','prior:v:one')).rejects.toThrow()
})

test('Takes hide yanked rows and refuse invalid or stale selections',async()=>{
 const routes={'/api/platform/takes?limit=50':{takes:[{take_id:'a',publisher:'North',transcript:'Hello'},{take_id:'b',publisher:'South',state:'yanked'},{take_id:'../bad',publisher:'North'}]}}
 const {run}=fixture(routes)
 const read=(key:string)=>run('a','c','Takes',key)
 expect((await read('')).rows.map(r=>r.key)).toEqual(['mine','blocks','listen:a'])
 expect((await read('listen:a')).body).toBe('Hello')
 await expect(read('listen:b')).rejects.toThrow()
 await expect(fixture(routes,true).run('a','c','Takes','')).rejects.toThrow()
})

import {book} from '../AutoradioLab/test-epub.ts'
test('EPUB chapters follow spine order and cannot escape the selected library',async()=>{
 const key='file:/Imported documents/A.epub'
 const open=(key:string,bytes=book(),changed=false)=>fixture({'/api/files/Imported%20documents/A.epub?disposition=inline':new Response(bytes)},changed).run('a','c','Imported documents',key)
 const index=await open(key)
 expect(index.rows.slice(0,2).map(x=>x.title)).toEqual(['First Chapter','Second Chapter'])
 const chapter=await open(index.rows[1].key)
 expect(chapter.preview.map(x=>x.text)).toContain('Quoted words here.')
 await expect(open(index.rows[1].key,book(),true)).rejects.toThrow()
 await expect(open('chapter:'+JSON.stringify(['/Other.epub','c1']))).rejects.toThrow()
 await expect(open(index.rows[1].key,book({chapters:[]}))).rejects.toThrow()
 expect((await open(key,new Uint8Array([0]))).rows.at(-1)?.key).toBe('extract')
})
import {originalBytes} from './workspace.ts'
test('originals refuse declared and streamed excess bytes and partial files',async()=>{
 for(const reply of [new Response('12',{headers:{'content-length':'4'}}),new Response('1234'),new Response('1',{status:206})])
  await expect(originalBytes(reply,3)).rejects.toThrow()
})

test('mail preserves folder, preview and unread state through thread selection',async()=>{
 const messages=[{id:'a',subject:'Re: Hello',snippet:'First'},{id:'b',subject:'Hello'}]
 for(const folder of ['sent','quarantine']){
  const {run}=fixture({['/api/email/messages?folder='+folder+'&limit=100']:{messages}})
  const page=await run('a','c','Mail',folder)
  expect(page.rows[0].snippet).toBe('First')
  expect(typeof page.rows[0].unread).toBe('boolean')
  expect((await run('a','c','Mail',page.rows[0].key)).rows.length).toBe(2)
 }
})

test('the writing surface restores the Markdown for this exact revision only',async()=>{
 const md='**Strong** [story](https://example.invalid/a)'
 for(const [content,expected] of [['Strong story',md],['Changed','Changed']]){
   const {run}=fixture({'/api/texture/documents/d':{doc_id:'d',current_revision_id:'r'},'/api/texture/revisions/r':{doc_id:'d',revision_id:'r',content,metadata:{editor_markdown:md}}})
   expect((await run('a','c','Textures','doc:d')).body).toBe(expected)
 }
})
test('chapter pictures pass only through the verified host, with fallback text for absent images',async()=>{
 const bytes=book({chapters:[{id:'c1',file:'ch1.xhtml',xhtml:'<body><img src="a.png" alt="Harbour"/><img src="absent.jpg" alt="Boat"/></body>'}],
   extra:[{name:'OEBPS/a.png',data:new Uint8Array([137,80,78,71,13,10,26,10])}]})
 let calls=0
 const open=(key:string,change=false)=>fixture({'/api/files/A.epub?disposition=inline':new Response(bytes)},change,plates=>{
   calls++
   expect(plates.map(p=>[p.alt,p.image.mime])).toEqual([['Harbour','image/png']])
   return ['plate-1']
 }).run('a','c','Files',key)
 const index=await open('file:/A.epub')
 const chapter=index.rows[0].key
 await expect(open(chapter,true)).rejects.toThrow()
 expect(calls).toBe(0)
 const result=await open(chapter)
 expect(calls).toBe(1)
 expect(JSON.stringify(result.preview)).not.toContain('bytes')
 expect(result.preview.find(b=>b.kind==='image')?.slot).toBe('plate-1')
 expect(result.preview.some(b=>b.text.includes('Boat'))).toBe(true)
 const noSlots=await fixture({'/api/files/A.epub?disposition=inline':new Response(bytes)},false,()=>[]).run('a','c','Files',chapter)
 expect(noSlots.preview.find(b=>b.text==='Harbour')?.kind).toBe('paragraph')
})

test('Files aligns quoted, ragged and tab-separated rows and identifies limited previews',async()=>{
 const read=async(name:string,s:string)=>(await fixture({['/api/files/'+name+'?disposition=inline']:new Response(s)}).run('a','c','Files','file:/'+name)).panels[0]
 const csv=await read('a.csv','City,Count\r\n"Port, Maine",42\r\nLondon')
 expect(csv.grid.map(r=>r.cells.map(c=>c.text))).toEqual([['City','Count'],['Port, Maine','42'],['London','']])
 expect(csv.grid[1].cells[1].numeric).toBe(true)
 expect((await read('a.tsv','Name\tValue\nA\t"two\nlines"')).grid[1].cells[1].text).toBe('two\nlines')
 const sample=await read('a.csv',('x,'.repeat(13)+'y\n').repeat(301))
 expect(sample.grid.length).toBe(300)
 expect(sample.grid[0].cells.length).toBe(12)
 expect(sample.title).toContain('Preview')
})

test('desk choices come from the active computer and expanded turns require the selected target',async()=>{
 const target={kind:'desk',slug:'management'}
 const rows=[{thread_id:'one',target,role:'user',text:'Question',turn_id:'u'}]
 const routes={'/api/chat/targets':{desks:[{slug:'management',label:'Management',accepts:['manual']},{slug:'other',label:'Other',accepts:['voice']}]},'/api/chat/threads/one':{thread_id:'one',target,rows}}
 const {run}=fixture(routes)
 expect((await run('a','c','Chat','targets')).rows.map(r=>r.key)).toEqual(['desk:management'])
 expect((await run('a','c','Chat','before:management:u:one')).thread).toEqual('one')
 await expect(run('a','c','Chat','before:other:u:one')).rejects.toThrow()
 await expect(fixture(routes,true).run('a','c','Chat','targets')).rejects.toThrow()
})

test('Mail keeps Cc, inline replies and signature with adjacent quotes grouped',async()=>{
 const {run}=fixture({'/api/email/messages/m':{message:{id:'m'},recipients:{cc:[{address:'editor@example.invalid',display:'Editor'}]},
   text_body:'First\n\n> Old\n\n> More\n\nSecond\n\n> Last\n\n-- \nName\nOffice'}})
 const result=await run('a','c','Mail','message:m')
 expect(result.envelope).toContain('Cc Editor <editor@example.invalid>')
 expect(result.preview.map(p=>[p.kind,p.text])).toEqual([['p','First'],['mail-quote','Old\n\nMore'],['p','Second'],['mail-quote','Last'],['sig','Name\nOffice']])
})

test('Notebook scorecard uses reported totals, never guesses from partial rows or another owner',async()=>{
 const path='/api/autoradio/learning?limit=200'
 const routes={[path]:{scorecard:{settled:8,heard_through:5,open:3,no_verdict:2,overdue:1},rows:[
   {claim_id:'c',title:'Harbour',status:'settled',heard_through:true,p_heard:0.7},
   {claim_id:'d',title:'Station',status:'no_verdict',no_verdict_reason:'failed'}]}}
 const score=(data:Record<string,unknown>,change=false)=>fixture(data,change).run('a','c','My notebook','score')
 const view=await score(routes)
 expect(view.body).toContain('5 of 8')
 expect(view.rows[0].detail).toContain('Heard through')
 expect(view.rows[1].detail).toContain('could not play')
 expect(view.doc).toBe('')
 expect((await score({[path]:{scorecard:{settled:0,open:2}}})).body).toContain('2 open')
 await expect(score({[path]:{rows:[]}})).rejects.toThrow()
 await expect(score(routes,true)).rejects.toThrow()
})

test('Behind this line keeps the filter through pagination, rejects unrelated rows and separates overall totals',async()=>{
 const path='/api/autoradio/learning?limit=200'
 const card={scorecard:{settled:100,heard_through:81,open:4},notebook:{found:true,lines:[{ref:'',text:'Heading'},{ref:'lesson:L1',text:'Try more jazz'}]}}
 const subset={...card,rows:[{claim_id:'id',title:'The Trio',caused_by:'lesson:L1',status:'open'}],next:'id +1'}
 const {run}=fixture({[path]:card,[path+'&line=lesson%3AL1']:subset,[path+'&line=lesson%3AL1&after=id%20%2B1']:{...subset,next:'',truncated:true}})
 const read=(key:string)=>run('a','c','My notebook',key)
 const page=await read('score')
 expect(page.rows.map(r=>r.title)).toEqual(['Try more jazz'])
 const filtered=await read(page.rows[0].key)
 expect(filtered.body).not.toContain('81 of 100')
 expect(filtered.rows[0].title).toBe('The Trio')
 expect((await read(filtered.more)).body).toContain('incomplete')
 subset.rows[0].caused_by='try:T2'
 await expect(read(page.rows[0].key)).rejects.toThrow()
})

test('Activity groups interleaved events, ages by response date, marks only unseen major events',async()=>{
 const path='/api/changelog?minor=1&limit=50'
 const events=['parent_used','update_progress','revision_committed','update_started'].map((kind,n)=>({
   level:n===1?'minor':'major',inbox_seq:5-n,changelog:{kind,occurred_at:'2026-12-28T15:10:00Z'}}))
 const {run}=fixture({[path]:Response.json({events,seen_seq:2},{headers:{Date:'Mon, 28 Dec 2026 15:15:00 GMT'}})})
 const view=await run('a','c','Activity','')
 expect(view.unreadCount).toBe(2)
 expect(view.rows.map(r=>r.snippet)).toEqual(['Your computer','Your computer','The desk','The paper and you'])
 expect(view.rows.map(r=>r.unread)).toEqual([false,false,true,true])
 expect(view.rows[0].detail).toContain('5 min ago')
})

test('formatted mail is released only after final identity and message checks',async()=>{
 const html='<p>Formatted alternative</p>'
 const route='/api/email/messages/m'
 const payload=(id:string,html_body:string)=>({[route]:{message:{id},text_body:'Plain message',html_body}})
 const received:string[]=[]
 const open=(id='m',change=false,body=html)=>fixture(payload(id,body),change,undefined,source=>received.push(source)).run('a','c','Mail','message:m')
 await expect(open('wrong')).rejects.toThrow()
 await expect(open('m',true)).rejects.toThrow()
 expect((await open('m',false,'')).hasOriginal).toBe(false)
 expect(received).toEqual([])
 const result=await open()
 expect(result.hasOriginal).toBe(true)
 expect(JSON.stringify(result)).not.toContain('Formatted alternative')
 expect(received).toEqual([html])
})

test('podcast subscriptions verify the requested computer and listener around the read',async()=>{
 const path='/api/podcast/subscriptions?limit=200'
 const body={subscriptions:[
  {owner_id:'a',feed_url:'https://Example.org/feed',title:'Morning'},
  {owner_id:'a',feed_url:'https://example.org/feed/',title:'Duplicate'},
  {owner_id:'a',feed_url:'https://reader:pass@example.org/private'},
  {owner_id:'a',feed_url:'http://example.org/plain'}
 ]}
 const read=(value:unknown,change=false,computer='c')=>fixture({[path]:value},change).run('a',computer,'Podcasts','')
 expect((await read(body)).rows.map(r=>r.title)).toEqual(['Morning'])
 expect((await read({subscriptions:null})).rows).toEqual([])
 await expect(read(body,true)).rejects.toThrow()
 await expect(read(body,false,'different')).rejects.toThrow()
 await expect(read({subscriptions:[{owner_id:'other',feed_url:'https://example.org/feed'}]})).rejects.toThrow()
 await expect(read({})).rejects.toThrow()
})

test('podcasts discard subscriptions if the active computer changes or cannot be checked',async()=>{
 for(const mode of ['switch','missing','offline']){
   let reads=0
   const load=workspace(async url=>{
     const path=new URL(String(url)).pathname
     if(path==='/auth/session')return Response.json({authenticated:true,user:{id:'a'}})
     if(path==='/api/compute/status'){
       if(!reads)return Response.json({computers:[{computer_id:'home',current:true}]})
       if(mode==='offline')return new Response(null,{status:503})
       return Response.json({computers:mode==='switch'?[{computer_id:'away',current:true}]:[]})
     }
     reads++
     return Response.json({subscriptions:[{owner_id:'a',feed_url:'https://example.org/news'}]})
   },'https://choir.news')
   await expect(load('a','','Podcasts','')).rejects.toThrow()
   expect(reads).toBe(1)
 }
})
