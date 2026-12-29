// Lost replies, changed computer, wrong desk, late account changes, mixed
// thread results and empty/oversize questions must never become success.
import {expect,test} from 'bun:test'
import {askClient,readAnswer} from './ask.ts'
const target={kind:'desk',slug:'autoradio'}
const turn={owner:'person',computer:'desk',thread:'thread',id:'turn',words:'Question',address:'/pub/a/v1',title:'A'}
const prompt={target,thread_id:'thread',turn_id:'turn',role:'user',text:'Question'}
const reply={...prompt,role:'desk',turn_id:'turn.r',parent_turn_id:'turn',text:'Answer',status:'completed'}
const thread={thread_id:'thread',target,rows:[prompt,reply]}
test('match both identities, desk and parent before displaying a reply',()=>{
 expect(readAnswer(thread,turn)).toBe('Answer')
 for(const change of [{parent_turn_id:'other'},{turn_id:'wrong'},{thread_id:'other'},{target:{...target,slug:'research'}},{status:'failed'}]){
   expect(readAnswer({...thread,rows:[prompt,{...reply,...change}]},turn)).toBe('')
 }
 expect(readAnswer({...thread,thread_id:'other'},turn)).toBe('')
 expect(readAnswer({...thread,rows:[reply]},turn)).toBe('')
})
function fixture(changeAt=99,computer='desk'){
 let checks=0
 const posts:unknown[]=[]
 const run=askClient(async(url,init)=>{
  const path=new URL(String(url)).pathname
  expect(init?.redirect).toBe('error')
  if(path==='/auth/session')return Response.json({authenticated:true,user:{id:++checks>=changeAt?'other':'person'}})
  if(path==='/api/compute/status')return Response.json({computers:[{computer_id:computer,current:true}]})
  expect(new Headers(init?.headers).get('X-Choir-Computer')).toBe('desk')
  if(path==='/api/chat/turns'){posts.push(JSON.parse(String(init?.body)));throw Error('lost reply')}
  if(path==='/api/chat/threads/thread')return Response.json(thread)
  throw Error('unexpected route')
 })
 return {run,posts}
}
test('reconcile a lost answer without a second POST and retain context',async()=>{
 const {run,posts}=fixture()
 expect((await run(turn,true)).answer).toBe('Answer')
 expect((await run(turn,false)).answer).toBe('Answer')
 expect(posts).toEqual([{turn_id:'turn',thread_id:'thread',words:'Question',target,page:{address:'/pub/a/v1',title:'A'}}])
})
test('refuse a changed computer or identity and withhold late replies',async()=>{
 for(const {run,posts} of [fixture(1),fixture(2),fixture(99,'other')]){
  expect((await run(turn,true)).answer).toBe('')
  expect(posts).toHaveLength(0)
 }
 expect((await fixture(3).run(turn,true)).answer).toBe('')
})
test('empty or oversize questions never post',async()=>{
 const {run,posts}=fixture()
 for(const words of ['  ','é'.repeat(1001)])expect((await run({...turn,words},true)).answer).toBe('')
 expect(posts).toHaveLength(0)
})
test('session changes after dispatch never claim the question was unsent',async()=>{
 const {run,posts}=fixture(3)
 expect((await run(turn,true)).state).toBe('uncertain-owner')
 expect(posts).toHaveLength(1)
})
test('settled failures, missing replies and explicit rejections are different outcomes',async()=>{
 for(const [http,status,expected] of [[400,'','refused'],[429,'','refused'],[200,'failed','failed'],[200,'interrupted','failed'],[200,'','unknown'],[503,'','unknown']] as const){
   const run=askClient(async url=>{
    const path=new URL(String(url)).pathname
    if(path==='/auth/session')return Response.json({authenticated:true,user:{id:'person'}})
    if(path==='/api/compute/status')return Response.json({computers:[{computer_id:'desk'}]})
    if(path==='/api/chat/turns')return new Response('',{status:http})
    return status?Response.json({...thread,rows:[prompt,{...reply,status}]}):new Response('',{status:404})
   })
   expect((await run(turn,true)).state).toBe(expected)
 }
 expect((await fixture(99,'other').run(turn,false)).state).toBe('uncertain-owner')
})
test('continuation validates its thread and sends only bounded prior context',async()=>{
 for(const mismatch of [true,false]){
  const posts:any[]=[]
  const run=askClient(async(url,init)=>{
   const path=new URL(String(url)).pathname
   if(path==='/auth/session')return Response.json({authenticated:true,user:{id:'person'}})
   if(path==='/api/compute/status')return Response.json({computers:[{computer_id:'desk'}]})
   if(path==='/api/chat/turns'){posts.push(JSON.parse(String(init?.body)));return new Response('',{status:400})}
   return Response.json({...thread,thread_id:mismatch?'wrong':'thread',rows:[...Array(9).fill(prompt),{...reply,text:'💬'.repeat(280)},{...reply,status:'failed'}]})
  })
  await run({...turn,id:'next',continuing:true},true)
  expect(posts.length).toBe(mismatch?0:1)
  if(!mismatch){
    expect(posts[0].history).toHaveLength(8)
    expect(posts[0].history.at(-1)).toEqual({role:'radio',text:'💬'.repeat(250)})
  }
 }
})

import {articleContext} from './ask.ts'
test('public context keeps a matching passage and the 48 KiB server limit on rune boundaries', async()=>{
 const {run,posts}=fixture()
 const address='https://choir.news/pub/texture/story/v2'
 const context=articleContext(address,'A narrow passage.','narrow passage')
 expect(context).toEqual({text:'narrow passage',selected:true,shortened:false})
 await run({...turn,address,text:context.text},true)
 expect(posts[0].page.text).toBe('narrow passage')
 expect(articleContext(address,'Public words','Private words').text).toBe('Public words')
 expect(articleContext('','Public words','').text).toBe('')
 const long=articleContext(address,'🐝'.repeat(13000),'')
 expect(long.shortened).toBe(true)
 expect(long.text).toBe('🐝'.repeat(12288))
})

test('a chosen desk is required on every row and on the wire, including after a lost reply',async()=>{
 const other={kind:'desk',slug:'management'}
 const ask={...turn,slug:other.slug,address:'',title:''}
 const answer={...thread,target:other,rows:thread.rows.map(row=>({...row,target:other}))}
 expect(readAnswer(answer,ask)).toBe('Answer')
 expect(readAnswer(thread,ask)).toBe('')
 expect(readAnswer({...answer,rows:[...answer.rows,prompt]},ask)).toBe('')
 const {run,posts}=fixture()
 expect((await run(ask,true)).state).toBe('unknown')
 expect(posts).toMatchObject([{target:other}])
 await run({...ask,continuing:true},true)
 await run({...ask,slug:'../wrong'},true)
 expect(posts.length).toBe(1)
})

test('typed macros resolve on the selected computer and never silently switch desks',async()=>{
 const posts:any[]=[]
 const run=askClient(async(url,init)=>{
   const path=new URL(String(url)).pathname
   if(path==='/auth/session')return Response.json({authenticated:true,user:{id:'person'}})
   if(path==='/api/compute/status')return Response.json({computers:[{computer_id:'desk',current:true}]})
   expect(new Headers(init?.headers).get('X-Choir-Computer')).toBe('desk')
   if(path==='/api/skills')return Response.json({skills:[{slug:'weekly',source:'owner',args:'required',target:'desk:autoradio'}]})
   if(path==='/api/chat/turns'){posts.push(JSON.parse(String(init?.body)));throw Error('lost reply')}
   throw Error('check')
 })
 await run({...turn,words:'/weekly harbour'},true)
 expect(posts[0].macro).toEqual({slug:'weekly',args:'harbour'})
 await run({...turn,words:'/weekly'},true)
 await run({...turn,words:'/weekly who',slug:'management'},true)
 expect(posts.length).toBe(1)
 await run({...turn,words:'/unknown'},true)
 expect(posts[1].macro).toBeUndefined()
 await run({...turn,words:'/weekly harbour'},false)
 expect(posts.length).toBe(2)
})

test('verified queue and document receipts settle without pretending a desk answered',async()=>{
 let slug='management',status='queued',result=''
 const run=askClient(async url=>{
  const path=new URL(String(url)).pathname
  if(path==='/auth/session')return Response.json({authenticated:true,user:{id:'person'}})
  if(path==='/api/compute/status')return Response.json({computers:[{computer_id:'desk',current:true}]})
  if(path!=='/api/chat/threads/thread')throw Error(path)
  const target={kind:'desk',slug}
  return Response.json({thread_id:'thread',target,rows:[{...prompt,target,status},...(result?[{...reply,target,status:result}]:[])]})
 })
 const read=async()=> (await run({...turn,slug},false)).state
 expect(await read()).toBe('queued')
 slug='autoradio'
 expect(await read()).toBe('unknown')
 slug='texture';status='submitted'
 expect(await read()).toBe('unknown')
 result='accepted'
 expect(await read()).toBe('accepted')
 result='failed'
 expect(await read()).toBe('failed')
})
