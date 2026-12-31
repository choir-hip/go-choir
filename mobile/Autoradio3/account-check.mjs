// Intercept every account call. Exercise the actual browser assertion through
// a disposable virtual authenticator without creating an account or a session.
import assert from 'node:assert/strict'
export async function accountCheck(page,base){
 const id=name=>page.getByTestId(name)
 const cdp=await page.context().newCDPSession(page)
 await cdp.send('WebAuthn.enable')
 const {authenticatorId}=await cdp.send('WebAuthn.addVirtualAuthenticator',{options:{protocol:'ctap2',transport:'internal',hasResidentKey:true,hasUserVerification:true,isUserVerified:true,automaticPresenceSimulation:true}})
 const rpId=new URL(base).hostname
 const pattern='**/auth/**'
 let deleteStarts=0,deleteFinishes=0
 let redemptions=0,recoveries=0,signed=false,finishes=0,current='fixture',switches=0
 await page.route(pattern,async r=>{
  const path=new URL(r.request().url()).pathname
  if(path==='/auth/session')return r.fulfill({json:signed?{authenticated:true,user:{id:current,email:'listener@example.invalid'}}:{authenticated:false}})
  if(path==='/auth/accounts')return r.fulfill({json:['fixture','second'].map(user_id=>({user_id,email:(user_id==='fixture'?'listener':user_id)+'@example.invalid',active:user_id===current,signed_in:true}))})
  if(path==='/auth/accounts/switch'){
   current=r.request().postDataJSON().user_id
   switches++
   return r.fulfill({json:{authenticated:true}})
  }
  if(path==='/auth/email/verify'){
   assert.deepEqual(r.request().postDataJSON(),{token:'choir_st_'+'q'.repeat(43)})
   redemptions++
   signed=true
   return r.fulfill({json:{ok:true,user:{id:current,email:'listener@example.invalid'}}})
  }
  if(path==='/auth/recovery/verify'){
   recoveries++
   assert.equal(r.request().postDataJSON().token,'choir_rt_'+'x'.repeat(43))
   return r.fulfill({json:{publicKey:{rp:{id:rpId,name:'Fixture'},challenge:Buffer.alloc(32,4).toString('base64url'),user:{id:'Aw',name:'listener@example.invalid',displayName:'Fixture'},pubKeyCredParams:[{type:'public-key',alg:-7}]}}})
  }
  if(path==='/auth/register/mail')return r.fulfill({json:{attempt_id:'registration'}})
  if(path==='/auth/register/begin')return r.fulfill({json:{publicKey:{
   challenge:Buffer.alloc(32,2).toString('base64url'),rp:{id:rpId,name:'Fixture'},
   user:{id:'Ag',name:'new',displayName:'New'},pubKeyCredParams:[{type:'public-key',alg:-7}]}}})
  if(path==='/auth/register/finish'){
   const data=r.request().postDataJSON()
   assert.ok(data.response.attestationObject&&data.response.clientDataJSON)
   assert.equal(data.clientExtensionResults,undefined)
   signed=true;current='fixture'
   return r.fulfill({json:{ok:true}})
  }
  if(path==='/auth/account/delete/begin'){
   deleteStarts++
   return r.fulfill({json:{publicKey:{challenge:Buffer.alloc(32,7).toString('base64url'),rpId,userVerification:'required'}}})
  }
  if(path==='/auth/account/delete/finish'){
   const body=r.request().postDataJSON()
   assert.ok(body.response.signature)
   assert.deepEqual(Object.keys(body).sort(),['id','rawId','response','type'])
   deleteFinishes++
   signed=false
   return r.fulfill({json:{ok:true,job_id:'fixture',purge_after:'2027-01-02T12:00:00Z'}})
  }
  if(path==='/auth/login/begin')return r.fulfill({json:{publicKey:{challenge:Buffer.alloc(32,1).toString('base64url'),rpId,userVerification:'required'}}})
  if(path==='/auth/login/finish'){
   const data=r.request().postDataJSON()
   assert.ok(data.response?.signature && data.response?.authenticatorData)
   finishes++;signed=true
   return r.fulfill({json:{ok:true}})
  }
  if(path==='/auth/logout'){signed=false;return r.fulfill({json:{ok:true}})}
  return r.abort()
 })
 try{
  await page.goto(base+'?app=1')
  await page.evaluate(async()=>{await navigator.credentials.create({publicKey:{challenge:new Uint8Array(32),rp:{name:'Fixture'},user:{id:new Uint8Array([1]),name:'fixture',displayName:'Fixture'},pubKeyCredParams:[{type:'public-key',alg:-7}],authenticatorSelection:{residentKey:'required'}}})})
  await id('bar-mark').click()
  await id('menu-settings').click()
  await id('account-open').click()
  await id('account-address').fill('listener@example.invalid')
  assert.equal(await id('launcher-dock').count(),0)
  await page.evaluate(()=>{
   Object.defineProperty(visualViewport,'height',{configurable:true,value:innerHeight-278})
   visualViewport.dispatchEvent(new Event('resize'))
  })
  await id('bar-mark').waitFor({state:'hidden'})
  assert.ok(await id('settings-page').evaluate(el=>el.getBoundingClientRect().bottom<=visualViewport.height+1))
  for(let i=0;i<6;i++){
   await page.keyboard.press('Tab')
   assert.ok(await page.evaluate(()=>!document.activeElement.closest('[data-testid=bar-now],[data-testid=launcher-dock]')))
  }
  await page.evaluate(()=>{
   delete visualViewport.height
   visualViewport.dispatchEvent(new Event('resize'))
  })
  await id('bar-mark').waitFor()
  await id('account-login').click()
  await id('account-logout').waitFor()
  assert.equal(finishes,1)
  await page.reload()
  await id('bar-mark').waitFor()
  await page.waitForFunction(()=>!document.querySelector('[data-testid=signedout-banner]'))
  await id('bar-mark').click()
  await id('menu-settings').click()
  await id('account-open').click()
  await id('account-logout').waitFor()
  await page.keyboard.press('Escape')
  await id('appearance-menu').waitFor({state:'detached'})
  assert.equal(await id('signedout-banner').count(),0)
  await id('bar-mark').click()
  await id('menu-settings').click()
  await id('account-open').click()
  await id('switch-member-1').click()
  await id('current-member').filter({hasText:'second@example.invalid'}).waitFor()
  assert.equal(switches,1)
  await id('account-logout').click()
  await id('account-address').waitFor()
  assert.equal(await id('account-address').inputValue(),'')
  assert.equal(signed,false)
  await id('account-address').fill('listener@example.invalid')
  await id('registration-mail').click()
  await id('registration-code').fill('12345678')
  assert.match(await id('signup-consent').innerText(),/16 or older/)
  for(const key of ['privacy','terms'])assert.equal(await id('signup-'+key).getAttribute('href'),'https://choir.news/'+key)
  await id('register-passkey').click()
  await id('account-logout').waitFor()
  assert.equal(signed,true)
  signed=false
  await page.goto(base+'recover#token=choir_rt_'+'x'.repeat(43))
  await id('verify-recovery').waitFor()
  assert.equal(recoveries,0)
  assert.equal(await page.evaluate(()=>location.hash.length),0)
  assert.equal(await id('frame-recover').count(),0)
  await id('verify-recovery').click()
  await id('replace-key').waitFor()
  assert.equal(signed,false)
  await id('replace-key').click()
  await id('account-logout').waitFor()
  assert.equal(recoveries,1)
  signed=false
  for(const suffix of ['/', '']){
   await page.goto(base+'signin/email'+suffix+'#token=choir_st_'+'q'.repeat(43))
   await id('email-link').waitFor()
   assert.equal(redemptions,0)
   assert.equal(await page.evaluate(()=>location.hash),'')
   assert.equal(await id('frame-emailLink').count(),0)
   if(suffix){
    await id('cancel-link').click()
    await id('account-login').waitFor()
    assert.equal(await id('email-link').count(),0)
   }
  }
  await id('email-link').click()
  await id('account-logout').waitFor()
  assert.equal(redemptions,1)
  await id('account-delete').click()
  await id('keep-account').click()
  assert.equal(deleteStarts,0)
  await id('account-delete').click()
  await id('confirm-delete').click()
  await id('account-field').getByText(/2027-01-02/).waitFor()
  assert.equal(deleteStarts,1)
  assert.equal(deleteFinishes,1)
  signed=false
  await page.goto(base+'signin/email#token=choir_rt_'+'x'.repeat(43))
  await id('account-login').waitFor()
  assert.equal(await page.evaluate(()=>location.hash),'')
  assert.equal(redemptions,1)
  assert.equal(recoveries,1)
  console.log('ok intercepted WebAuthn assertion, switch, logout, email proof and creation')
 }finally{
  await cdp.send('WebAuthn.removeVirtualAuthenticator',{authenticatorId})
  await cdp.detach()
  await page.unroute(pattern)
 }
}
