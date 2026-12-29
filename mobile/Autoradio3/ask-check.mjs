// Lose the POST result, change the draft, reconcile by read and sign out.
import assert from 'node:assert/strict'
export async function askCheck(page,base){
 const id=name=>page.getByTestId(name)
 const routes=['**/auth/session','**/api/compute/status','**/api/chat/turns','**/api/chat/threads/*','**/api/chat/threads?**','**/api/chat/targets','**/api/skills']
 let earlier=[]
 let owner='first',posts=0,body,ready=false,offline=false,refuse=false
 await page.route(routes[6],r=>r.fulfill({json:{skills:[{slug:'weekly',name:'Weekly brief',description:'Summarize headlines',source:'owner',target:'desk:autoradio',args:'required'},{slug:'manage',name:'Manage',source:'repo',target:'desk:management'}]}}))
 await page.route(routes[5],r=>r.fulfill({json:{desks:[{slug:'management',label:'Management',accepts:['manual']},{slug:'autoradio',label:'Autoradio',accepts:['manual']}]}}))
 await page.route(routes[0],r=>offline?r.abort():r.fulfill({json:{authenticated:true,user:{id:owner,email:'fixture@example.invalid'}}}))
 await page.route(routes[1],r=>r.fulfill({json:{computers:[{computer_id:'fixture',current:true}]}}))
 await page.route(routes[2],r=>{
   assert.equal(r.request().headers()['x-choir-computer'],'fixture')
   if(posts===2){
     const {thread_id,turn_id,target,words}=body
     earlier=[{thread_id,turn_id,target,role:'user',text:words},{thread_id,turn_id:turn_id+'.r',target,role:'desk',text:'Earlier answer',status:'completed'}]
   }
   posts++
   body=r.request().postDataJSON()
   if(refuse)return r.fulfill({status:400,body:''})
   return r.abort()
 })
 await page.route(routes[4],r=>r.fulfill({json:{threads:[{thread_id:body.thread_id,target:body.target,title:'Earlier question',turn_count:1}]}}))
 await page.route(routes[3],r=>{
   const {thread_id,turn_id,target,words}=body
   assert.equal(new URL(r.request().url()).pathname,'/api/chat/threads/'+thread_id)
   assert.equal(r.request().headers()['x-choir-computer'],'fixture')
   const prompt={thread_id,turn_id,target,role:'user',text:words}
   if(target.slug==='management')return r.fulfill({json:{thread_id,target,rows:[{...prompt,status:'queued'}]}})
   const reply={...prompt,role:'desk',turn_id:turn_id+'.r',parent_turn_id:turn_id,text:'A verified answer',status:'completed'}
   return r.fulfill({json:{thread_id,target,rows:ready?[...earlier.filter(row=>row.thread_id===thread_id),prompt,reply]:[prompt]}})
 })
 try{
   await page.goto(base)
   await id('bar-now').getByRole('textbox',{name:'Ask Autoradio'}).waitFor()
   assert.equal(await id('ask-open').count(),0)
   await id('ask-draft').click()
   // Simulate the visual viewport shrinking without resizing the layout viewport.
   assert.ok(await id('ask-draft').evaluate(el=>parseFloat(getComputedStyle(el).fontSize)>=17))
   await page.evaluate(()=>{
     Object.defineProperty(visualViewport,'height',{configurable:true,value:innerHeight-278})
     visualViewport.dispatchEvent(new Event('resize'))
   })
   await page.waitForFunction(()=>{
     const bar=document.querySelector('[data-testid=bar-now]').getBoundingClientRect()
     return Math.abs(bar.bottom-visualViewport.height)<=12 && bar.left>=0 && bar.right<=innerWidth
   })
   assert.equal(await id('ask-expand').count(),0)
   const prompt=id('ask-draft')
   const idle=(await prompt.boundingBox()).height
   await prompt.fill('First thought')
   await prompt.press('Shift+Enter')
   await page.keyboard.insertText('Second thought')
   assert.equal(await prompt.inputValue(),'First thought\nSecond thought')
   assert.equal(posts,0)
   await prompt.fill('Long question with context. '.repeat(22))
   const full=await prompt.boundingBox()
   assert.ok(full.height>idle && full.height<=150)
   assert.ok(await prompt.evaluate(el=>el.scrollWidth<=el.clientWidth && el.scrollHeight>el.clientHeight))
   assert.ok(await id('bar-now').evaluate(el=>Math.abs(el.getBoundingClientRect().bottom-visualViewport.height)<=12))
   assert.ok(await id('ask-send').evaluate(el=>el.getBoundingClientRect().bottom<=visualViewport.height))
   await prompt.dispatchEvent('keydown',{key:'Enter',isComposing:true})
   assert.equal(posts,0)
   await page.evaluate(()=>{
     delete visualViewport.height
     visualViewport.dispatchEvent(new Event('resize'))
   })
   await id('ask-draft').fill('https://example.invalid')
   await id('ask-send').click()
   await id('ask-draft').fill('Second draft')
   await id('ask-expand').click()
   await id('ask-check').waitFor()
   assert.equal(await id('ask-send').isDisabled(),true)
   assert.equal(await id('ask-turns').getByTestId('ask-check').count(),0)
   await page.setViewportSize({width:320,height:280})
   await page.waitForFunction(()=>{
     const check=document.querySelector('[data-testid=ask-check]').getBoundingClientRect()
     const bar=document.querySelector('[data-testid=bar-now]').getBoundingClientRect()
     return check.top>=0 && check.bottom<=bar.top && bar.bottom<=innerHeight
   })
   await page.setViewportSize({width:390,height:844})
   ready=true
   await id('ask-check').click()
   await id('ask-answer').waitFor()
   assert.equal(await id('ask-answer').innerText(),'A verified answer')
   assert.equal(await id('ask-draft').inputValue(),'Second draft')
   assert.equal(posts,1)
   assert.equal(body.words,'https://example.invalid')
   const original=await id('ask-draft').elementHandle()
   await id('ask-history').click()
   await id('ask-panel').getByTestId('item-Chat-0').waitFor()
   assert.equal(await id('frame-Chat').count(),0)
   assert.ok(await original.evaluate(el=>el.isConnected && el.value==='Second draft'))
   assert.equal(await id('ask-send').count(),0)
   await id('item-Chat-0').click()
   await id('body-Chat').filter({hasText:'A verified answer'}).waitFor()
   assert.equal(posts,1)
   assert.equal(await id('continue-thread').isDisabled(),true)
   await id('ask-draft').click()
   await id('ask-send').waitFor()
   assert.equal(await id('ask-draft').inputValue(),'Second draft')
   await id('ask-close').click()
   offline=true
   await id('ask-draft').click()
   await id('ask-reconnect').waitFor()
   offline=false
   await id('ask-reconnect').click()
   await id('ask-send').waitFor()
   assert.equal(await id('ask-draft').inputValue(),'Second draft')
   await id('ask-new').click()
   refuse=true
   await id('ask-send').click()
   await id('ask-restore').click()
   assert.equal(await id('ask-draft').inputValue(),'Second draft')
   await id('ask-close').click()
   owner='second'
   await id('ask-draft').click()
   await id('ask-send').waitFor()
   assert.equal(await id('ask-draft').inputValue(),'')
   assert.equal(await id('ask-answer').count(),0)
   assert.equal(await id('ask-question').count(),0)
   assert.equal(await id('ask-check').count(),0)
   owner='first'
   refuse=false
   await id('ask-close').click()
   await id('ask-draft').click()
   await id('ask-history').click()
   await id('item-Chat-0').click()
   await id('continue-thread').click()
   await id('ask-prior').filter({hasText:'Second draft'}).waitFor()
   await id('ask-expand').click()
   await id('ask-prior').filter({hasText:'Second draft'}).waitFor()
   assert.equal(posts,2)
   const selected=body.thread_id
   await prompt.fill('Continue here\nwith details')
   await prompt.press('Enter')
   await id('ask-answer').waitFor()
   await id('ask-prior').filter({hasText:'Earlier answer'}).waitFor()
   assert.equal(body.words,'Continue here\nwith details')
   assert.equal((await prompt.boundingBox()).height,idle)
   assert.doesNotMatch(await id('ask-prior').innerText(),/Continue here/)
   await id('ask-draft').fill('Third draft')
   await id('ask-expand').click()
   assert.equal(await id('ask-draft').inputValue(),'Third draft')
   assert.equal(body.thread_id,selected)
   assert.deepEqual(body.history,[{role:'listener',text:'Second draft'},{role:'radio',text:'A verified answer'}])
   assert.equal(posts,3)
   const bare='/pub/texture/context',permalink=bare+'/v2'
   const route='**/api/platform/publications/resolve**'
   await page.route(route,r=>r.fulfill({json:{
     route:{path:bare,bare,permalink,state:'active'},publication:{kind:'story',state:'published',id:'article',slug:'context',title:'Harbour'},
     version:{revision:2,id:'rev2',content_hash:'a',source_revision_hash:'b',projection_hash:'c',manifest_hash:'d',published_at:'2026-12-27T20:00:00Z'},
     citations:[],references:[],artifact:{body_doc:{schema:'choir.texture_doc.v1'},manifest_id:'test',media_type:'text/plain',render_model:[],content:'A narrow passage. More about the harbour.'}
   }}))
   try{
     await page.goto(base+'read?page='+encodeURIComponent(permalink))
     await id('reader-content').evaluate(el=>{
       const text=el.firstChild
       const range=document.createRange()
       range.setStart(text,2);range.setEnd(text,16)
       const sel=getSelection();sel.removeAllRanges();sel.addRange(range)
     })
     await id('ask-draft').click()
     await id('ask-passage').filter({hasText:'narrow passage'}).waitFor()
     assert.equal(posts,3)
     await id('ask-draft').fill('How wide?')
     await id('ask-send').click()
     await id('ask-answer').waitFor()
     assert.deepEqual(body.page,{address:'https://choir.news'+permalink,title:'Harbour',text:'narrow passage'})
     assert.ok((await id('ask-turns').boundingBox()).height<160)
     await page.getByRole('button',{name:'Remove',exact:true}).click()
     assert.equal(await id('ask-passage').count(),0)
     await id('ask-new').click()
     await page.getByRole('button',{name:'Remove',exact:true}).click()
     await id('ask-draft').fill('Another question. '.repeat(80))
     await id('ask-send').click()
     await id('ask-answer').waitFor()
     assert.deepEqual(body.page,{address:'',title:''})
     await page.waitForFunction(()=>{
       const box=document.querySelector('[data-testid=ask-turns]').getBoundingClientRect()
       const answer=document.querySelector('[data-testid=ask-answer]').getBoundingClientRect()
       return answer.top>=box.top-1 && answer.top+22<=box.bottom+1
     })
     await id('ask-new').click()
     await id('ask-draft').fill('Which work is active?')
     await id('ask-target').click()
     await id('item-Chat-0').filter({hasText:'Management'}).click()
     assert.equal(await id('ask-draft').inputValue(),'Which work is active?')
     await id('ask-send').click()
     await id('ask-receipt').filter({hasText:'Queued for Management'}).waitFor()
     assert.equal(await id('ask-check').count(),0)
     assert.deepEqual(body.target,{kind:'desk',slug:'management'})
     assert.deepEqual(body.page,{address:'',title:''})
     assert.equal(await id('ask-target').count(),0)
     await id('ask-new').click()
     await id('ask-target').filter({hasText:'Autoradio'}).waitFor()
     const count=posts
     await id('ask-draft').fill('/weekly harbour')
     await id('ask-target').click()
     await id('item-Chat-0').filter({hasText:'Management'}).click()
     assert.equal(await id('ask-draft').inputValue(),'harbour')
     await id('ask-draft').fill('/manage harbour')
     await id('ask-target').click()
     await id('item-Chat-1').filter({hasText:'Autoradio'}).click()
     assert.equal(await id('ask-draft').inputValue(),'harbour')
     await id('ask-draft').fill('/weekly harbour')
     await id('ask-skills').click()
     await id('skill-weekly').click()
     assert.equal(await id('ask-draft').inputValue(),'/weekly harbour')
     await id('ask-target').click()
     await id('item-Chat-0').filter({hasText:'Management'}).click()
     assert.equal(await id('ask-draft').inputValue(),'harbour')
     await id('ask-skills').click()
     await id('skill-manage').click()
     assert.equal(await id('ask-draft').inputValue(),'/manage harbour')
     await id('ask-target').click()
     await id('item-Chat-1').filter({hasText:'Autoradio'}).click()
     assert.equal(await id('ask-draft').inputValue(),'harbour')
     await id('ask-skills').click()
     await id('skill-filter').fill('headlines')
     await id('skill-weekly').click()
     assert.equal(await id('ask-draft').inputValue(),'/weekly harbour')
     await id('ask-skills').click()
     await id('skill-weekly').click()
     assert.equal(await id('ask-draft').inputValue(),'/weekly harbour')
     assert.equal(posts,count)
     await id('ask-send').click()
     await id('ask-answer').waitFor()
     assert.deepEqual(body.macro,{slug:'weekly',args:'harbour'})
   }finally{await page.unroute(route)}
   console.log('ok Ask reconciles a lost reply, retains later typing and isolates owners')
 }finally{for(const pattern of routes)await page.unroute(pattern)}
}
