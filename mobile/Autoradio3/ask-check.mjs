// Lose the POST result, change the draft, reconcile by read and sign out.
import assert from 'node:assert/strict'
export async function askCheck(page,base){
 const id=name=>page.getByTestId(name)
 const routes=['**/auth/session','**/api/compute/status','**/api/chat/turns','**/api/chat/threads/*']
 let owner='first',posts=0,body,ready=false,offline=false,refuse=false
 await page.route(routes[0],r=>offline?r.abort():r.fulfill({json:{authenticated:true,user:{id:owner,email:'fixture@example.invalid'}}}))
 await page.route(routes[1],r=>r.fulfill({json:{computers:[{computer_id:'fixture',current:true}]}}))
 await page.route(routes[2],r=>{
   assert.equal(r.request().headers()['x-choir-computer'],'fixture')
   posts++
   body=r.request().postDataJSON()
   if(refuse)return r.fulfill({status:400,body:''})
   return r.abort()
 })
 await page.route(routes[3],r=>{
   const {thread_id,turn_id,target,words}=body
   assert.equal(new URL(r.request().url()).pathname,'/api/chat/threads/'+thread_id)
   assert.equal(r.request().headers()['x-choir-computer'],'fixture')
   const prompt={thread_id,turn_id,target,role:'user',text:words}
   const reply={...prompt,role:'desk',turn_id:turn_id+'.r',parent_turn_id:turn_id,text:'A verified answer',status:'completed'}
   return r.fulfill({json:{thread_id,target,rows:ready?[prompt,reply]:[prompt]}})
 })
 try{
   await page.goto(base)
   await id('bar-now').getByRole('textbox',{name:'Ask Autoradio'}).waitFor()
   assert.equal(await id('ask-open').count(),0)
   await id('ask-draft').click()
   await id('ask-draft').fill('https://example.invalid')
   await id('ask-send').click()
   await id('ask-draft').fill('Second draft')
   await id('ask-expand').click()
   await id('ask-check').waitFor()
   assert.equal(await id('ask-send').isDisabled(),true)
   ready=true
   await id('ask-check').click()
   await id('ask-answer').waitFor()
   assert.equal(await id('ask-answer').innerText(),'A verified answer')
   assert.equal(await id('ask-draft').inputValue(),'Second draft')
   assert.equal(posts,1)
   assert.equal(body.words,'https://example.invalid')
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
   console.log('ok Ask reconciles a lost reply, retains later typing and isolates owners')
 }finally{for(const pattern of routes)await page.unroute(pattern)}
}
