import {frontCheck} from "./front-check.mjs"
import assert from "node:assert/strict"
import {workspaceCheck} from "./workspace-check.mjs"
import {askCheck} from "./ask-check.mjs"
import {accountCheck} from './account-check.mjs'
import {showsCheck} from './shows-check.mjs'
import {desktopCheck,revisionCheck,backgroundScrollCheck} from './desktop-check.mjs'
// Failures: delayed menu, static swatches, lost choices, OS scheme ignored,
// lost font fallbacks, card subtitle inheriting the surrounding family, empty feed mistaken for a broken theme, wrong card font, root-relative modules, and a deep link escaping the preview.
import fs from 'node:fs'
import { execFileSync } from 'node:child_process'
import path from 'node:path'
const pnpm = path.join(process.env.FRONTEND, 'node_modules/.pnpm')
const { chromium, webkit } = await import(path.join(pnpm,fs.readdirSync(pnpm).find(n=>n.startsWith('playwright@')),'node_modules/playwright/index.mjs'))
const browser = await (process.env.THEME_BROWSER==='webkit' ? webkit : chromium).launch(rootArgs())
function rootArgs(){
 return process.env.STATIC_WEB && process.env.THEME_BROWSER!=='webkit' ? {args:['--use-fake-device-for-media-stream','--use-fake-ui-for-media-stream']} : {}
}
const root = process.env.STATIC_WEB
const base = process.env.BASE || 'https://choir.news/'
const prefix=new URL(base).pathname
if(!prefix.endsWith('/')) throw Error('Expected trailing slash on base URL')
try {
 const page = await browser.newPage({viewport:{width:390,height:844},colorScheme:'light'})
 page.setDefaultTimeout(3500)
 const id = name => page.getByTestId(name)
 const check = (yes,msg) => { if(!yes) throw Error(msg); console.log('ok',msg) }
 async function observeExit(){
   await id('appearance-menu').evaluate(sheet=>{
     window.exitCompleted=false
     window.exitCancelled=false
     sheet.addEventListener('transitioncancel',event=>{
       if(event.target===sheet && event.propertyName==='opacity' && sheet.hasAttribute('inert'))window.exitCancelled=true
     })
     sheet.addEventListener('transitionend',event=>{
       if(event.target===sheet && event.propertyName==='opacity' && sheet.inert){
         window.exitCompleted=sheet.isConnected && Number(getComputedStyle(sheet).opacity)===0
       }
     })
   })
 }
 const checkExit=async()=>check(await page.evaluate(()=>window.exitCompleted && !window.exitCancelled),'tray reaches zero opacity before retirement')
 const errors=[]
 page.on('pageerror',e=>errors.push(e.message.slice(0,100)))
 page.on('request',r=>{if(/^\/exact3\/(?:assets\/|exact-(?:app-)?modules[./]|exact-pkg\/)/.test(new URL(r.url()).pathname)) errors.push('legacy exact3 asset')})
 page.on('response',r=>{const u=new URL(r.url());if(u.origin===new URL(base).origin && u.pathname.startsWith(prefix) && !u.pathname.startsWith('/api/') && !u.pathname.startsWith('/auth/') && r.status()>=400)errors.push('missing preview resource '+u.pathname)})
 const intercept=r=>{
   const p=new URL(r.request().url()).pathname
   if(p==='/auth/session')return r.fulfill({json:{authenticated:false}})
   if(p.startsWith('/api/'))return r.fulfill({json:p.includes('resolve')?{route:{bare:'/pub/test',permalink:'/pub/test/v1'},title:'Test',artifact:{render_model:[]}}:p.includes('clips')?{clips:[]}:{stories:[]}})
   if(!p.startsWith(prefix)) return r.abort()
   const file=path.resolve(root,p.slice(prefix.length)||'index.html')
   return file.startsWith(root+'/') && fs.existsSync(file) && fs.statSync(file).isFile()?r.fulfill({path:file}):r.fulfill({path:path.join(root,'shell.html')})
 }
 await frontCheck(browser,base,root?intercept:r=>{
   const u=new URL(r.request().url())
   if(u.href.startsWith(base))return r.continue()
   if(u.pathname==='/auth/session')return r.fulfill({json:{authenticated:false}})
   if(u.pathname.includes('podcast-clips'))return r.fulfill({json:{clips:[]}})
   return r.abort()
 })
 if(root){
   await page.route('**/*',intercept)
   const leadPage=await browser.newPage({viewport:{width:1440,height:900}})
   try{
    leadPage.on('pageerror',e=>errors.push(e.message.slice(0,100)))
    await leadPage.route('**/*',intercept)
    const bare='/pub/texture/estuary'
    const title='The estuary restoration project reaches a new milestone after the council approves the final funding plan'
    await leadPage.route('**/api/platform/publications/front**',r=>r.fulfill({json:{stories:[{
      title,dek:'Report',latest_revision:1,route:{bare,permalink:bare+'/v1'}
    }]}}))
    // A lead width read must not change headline type in the same
    // observer delivery. WebKit defers the resulting height notification.
    await leadPage.addInitScript(()=>{
      if(!location.pathname.endsWith('/paper'))return
      window.firstShowPadding=null
      window.leadReads=0
      window.leadReflows=0
      window.ResizeObserver=class extends ResizeObserver{
        constructor(callback){
          super((entries,observer)=>{
            const show=entries.find(e=>e.target.dataset.testid==='show-0')
            if(show && window.firstShowPadding===null)window.firstShowPadding=getComputedStyle(show.target).paddingInlineStart
            const lead=entries.find(e=>e.target.dataset.testid==='paper-field-0')
            const title=lead && document.querySelector('[data-testid=story-layout-0]')?.firstElementChild
            const before=title && getComputedStyle(title).fontSize
            callback(entries,observer)
            if(title && title.isConnected){
              window.leadReads++
              if(getComputedStyle(title).fontSize!==before)window.leadReflows++
            }
          })
        }
      }
    })
    const settled=async size=>{
      await leadPage.waitForFunction(px=>{
        const title=document.querySelector('[data-testid=story-layout-0]')?.firstElementChild
        return window.leadReads>0 && title && title.offsetHeight>px*2 && getComputedStyle(title).fontSize===px+'px'
      },size)
      await leadPage.getByTestId('paper-field-0').getByTestId('field-contour').waitFor()
      check(await leadPage.evaluate(()=>window.leadReflows===0),'lead type settles outside resize delivery at '+size+'px')
    }
    await leadPage.goto(base+'paper')
    await settled(30)
    for(let n=0;n<2;n++){
      await leadPage.reload()
      await settled(30)
    }
    await leadPage.getByTestId('zoom-paper').click()
    await settled(36)
    await leadPage.setViewportSize({width:390,height:844})
    await settled(25)
    await leadPage.route('**/api/platform/podcast-popular**',r=>r.fulfill({json:{feeds:[{feed_url:'https://publisher.example/rss',title}]}}))
    await leadPage.getByTestId('bar-mark').click()
    await leadPage.getByTestId('menu-podcasts').click()
    await leadPage.waitForFunction(()=>window.firstShowPadding!==null)
    check(await leadPage.evaluate(()=>window.firstShowPadding==='14px'),'show rows have final padding before first paint measurement')
   }finally{await leadPage.close()}
 }
 const wheelPage=await browser.newPage()
 try{
   wheelPage.setDefaultTimeout(9000)
   wheelPage.on('pageerror',e=>errors.push(e.message.slice(0,100)))
   if(root){
     await wheelPage.route('**/*',intercept)
     const stories=Array.from({length:20},(_,n)=>{
       const bare='/pub/texture/estuary-'+n
       return {title:'Estuary report '+n,dek:'Field notes',latest_revision:1,route:{bare,permalink:bare+'/v1'}}
     })
     await wheelPage.route('**/api/platform/publications/front**',r=>r.fulfill({json:{stories}}))
   }
   await backgroundScrollCheck(wheelPage,base)
 }finally{await wheelPage.close()}
 // A hidden accessibility node can leave a fully painted exit clone.
 // Compare the same Paper pixels, excluding the moving player at the foot.
 if(browser.browserType().name()==='chromium'){
   if(root){
     const {parseLegalMarkdown}=await import('../../frontend/src/lib/legal-markdown.js')
     const sensitive=[]
     const watch=r=>{if(/^\/(auth|api\/compute)\//.test(new URL(r.url()).pathname))sensitive.push(new URL(r.url()).pathname)}
     page.on('request',watch)
     for(const [route,file] of [['privacy','privacy-policy'],['terms','terms-of-service'],['support','support'],['contact','contact']]){
       const blocks=parseLegalMarkdown(fs.readFileSync(new URL('../../frontend/public/legal/'+file+'.md',import.meta.url),'utf8'))
       for(const suffix of ['','/']){
         await page.goto(base+route+suffix)
         const body=id('policy-body')
         await body.getByRole('heading').first().waitFor()
         assert.deepEqual(await body.locator(':scope > *').allTextContents(),blocks.map(b=>b.text))
         assert.equal(await id('bar-now').isVisible(),false)
         assert.ok(await body.evaluate(el=>el.scrollWidth<=el.clientWidth+1))
       }
     }
     page.off('request',watch)
     assert.deepEqual(sensitive,[])
     await id('policy-privacy').click()
     await id('policy-body').getByRole('heading').first().filter({hasText:'Privacy Policy'}).waitFor()
     await page.goBack()
     await id('policy-body').getByRole('heading').first().filter({hasText:'Contact Choir'}).waitFor()
     await id('policy-home').click()
     await id('bar-now').waitFor()
     console.log('ok direct public documents match every published paragraph without an account')
   }
   if(root){
     for(const [path,name] of [['p/file','Files'],['?page=mailbox','Mail'],['#/p/notebook','My notebook'],['p/imported/','Imported documents'],['p/textures','Textures']]){
       await page.goto(base+path)
       const prompt=id('private-signin-'+name)
       await prompt.waitFor()
       if(name==='Mail'){
         await page.reload()
         await prompt.waitFor()
         await id('bar-mark').click()
         await id('menu-paper').click()
         await id('paper-radio').waitFor()
         await page.goBack()
         await prompt.waitFor()
         await id('private-login-Mail').click()
         await id('account-login').waitFor()
         await id('menu-close').click()
         await prompt.waitFor()
       }
       await page.locator('[id="kept-'+name+'"]').click()
       await prompt.waitFor({state:'detached'})
       await page.waitForURL(base)
     }
     const archive='**/api/platform/retrieval/search?*'
     await page.route(archive,r=>r.fulfill({json:{results:[{title:'Outside this edition',route_path:'/pub/texture/past',snippet:'A buried phrase'}]}}))
     await page.goto(base+'?app=1')
     await id('bar-mark').click()
     await id('launcher-search').fill('buried phrase')
     await id('launcher-hit').filter({hasText:'Outside this edition'}).click()
     await page.waitForURL(url=>decodeURIComponent(url.pathname)==='/pub/texture/past')
     await page.unroute(archive)
     await page.goto(base+'p/settings/account')
     await id('account-login').waitFor()
     await page.goto(base+'unrecognized')
     await id('public-landing').waitFor()
     await page.goto(base+'?app=1')
     await id('bar-mark').waitFor()
     await page.setViewportSize({width:1200,height:800})
     await id('bar-mark').click()
     await id('menu-settings').click()
     await id('settings-appearance').click()
     await id('raise-home').click({position:{x:8,y:8}})
     await id('banner-login').click()
     await id('move-Settings').filter({hasText:'Account'}).waitFor()
     await page.setViewportSize({width:390,height:844})
     await id('account-login').waitFor()
     await page.goto(base+'p/settings')
     await id('settings-appearance').waitFor()
     for(const name of ['bar-mark','ask-draft'])assert.ok(await id(name).evaluate(el=>{
       const b=el.getBoundingClientRect()
       return el.contains(document.elementFromPoint(b.left+b.width/2,b.top+b.height/2))
     }))
     await id('ask-draft').click()
     await id('settings-page').waitFor({state:'detached'})
     assert.ok(await id('ask-draft').evaluate(el=>el===document.activeElement))
     await page.goto(base+'p/choir-desk')
     await id('bar-mark').click()
     await id('dock-dismiss-Choir Desk').click()
     await id('desk-close').waitFor({state:'detached'})
     await page.waitForURL(base)
     await page.goto(base+'p/settings')
     await id('settings-appearance').waitFor()
     await id('menu-close').click()
     await page.waitForURL(base)
     await page.goto(base+'p/choir-desk')
     await id('bar-mark').click()
     await id('launcher-dock').getByRole('button',{name:'Choir Desk',exact:true}).click()
     await id('desk-close').click()
     await page.waitForURL(base)
     console.log('ok private app bookmarks, sign-in return, desk and settings')
   }
   if(root) await desktopCheck(page,base)
   if(root) await revisionCheck(page,base)
   if(root) await showsCheck(page,base)
   else {
     // Exercise the deployed bundle, never a real signed-in library. Use
     // a separate context so fixture follows cannot affect public checks.
     const listener=await browser.newPage({viewport:{width:390,height:844},serviceWorkers:'block'})
     try{
       listener.setDefaultTimeout(12000)
       listener.on('pageerror',e=>errors.push(e.message.slice(0,100)))
       listener.on('response',r=>{
         if(r.url().startsWith(base)&&r.status()>=400)errors.push('missing Shows preview resource')
       })
       listener.on('requestfailed',r=>{
         if(r.url().startsWith(base)&&r.failure()?.errorText!=='net::ERR_ABORTED')errors.push('failed Shows preview request')
       })
       await listener.route('**/*',r=>{
         const u=new URL(r.request().url())
         if(u.href.startsWith(base)&&r.request().method()==='GET')return r.continue()
         if(u.origin===new URL(base).origin&&r.request().method()==='GET'){
           if(u.pathname==='/api/platform/podcast-clips')return r.fulfill({json:{clips:[]}})
           if(u.pathname==='/api/platform/publications/front')return r.fulfill({json:{stories:[]}})
         }
         errors.push('unexpected Shows request '+r.request().method()+' '+u.pathname)
         return r.abort()
       })
       await showsCheck(listener,base)
     }finally{await listener.close()}
   }
   if(root) await accountCheck(page,base)
   if(root) await askCheck(page,base)
   if(root) await workspaceCheck(page,base)
   if(root){
     const endpoint='**/api/desk/choir/textures'
     const mod=new URL('../AutoradioLab/choir-desk-v4-model.ts',import.meta.url).pathname
     const textures=JSON.parse(execFileSync('bun',['-e',`import {fallbackChoirDeskV4Bundles as bundles} from ${JSON.stringify(mod)};console.log(JSON.stringify(bundles()))`],{encoding:'utf8'}))
     textures[0].bodyDoc.doc.content.push(JSON.parse(fs.readFileSync(new URL("./desk-chart.test.json",import.meta.url))))
     let tier='owner'
     await page.route(endpoint,r=>r.fulfill({json:{schemaVersion:'choir.desk.textures.v4',tier,textures,stale:true}}))
     await page.setViewportSize({width:390,height:844})
     await page.goto(base+'?app=1')
     await id('bar-mark').click()
     await id('launcher-grid').getByTestId('menu-choir-desk').click()
     await id('desk-error').waitFor()
     tier='public'
     await id('desk-refresh').click()
     await id('desk-reading').waitFor()
     for(const section of ['Health','Architecture','Briefing']){
       await id('desk-'+section).click()
       if(section!=='Health')await id('texture-graph').first().locator('path').first().waitFor()
       if(section==='Briefing')await id('texture-chart').first().waitFor()
       await page.locator('[data-testid^="desk-detail-"]').first().click()
       await id('desk-expanded').waitFor()
     }
     await id('texture-scene').first().locator('button').first().click()
     await id('texture-graph').first().locator('[data-testid=cue-focus]').first().waitFor()
     const live='**/api/desk/choir/public-telemetry'
     await page.route(live,r=>r.fulfill({json:{schemaVersion:'choir.telemetry.v0',tier:'public',measuredAt:'',stale:true,
       sources:[],computers:[],activity:[],health:{status:'ok',summary:'Live paper reading',newestStoryMin:2,diskUsedPct:-1,walMiB:-1,pendingRoutes:-1,lastFlushAt:''}}}))
     await id('desk-Live').click()
     await id('desk-reading').filter({hasText:'Live paper reading'}).waitFor()
     assert.match(await id('desk-reading').innerText(),/Older reading/)
     await page.unroute(live)
     await id('bar-mark').click()
     await id('launcher-dock').getByRole('button',{name:'Choir Desk',exact:true}).click()
     await id('desk-close').click()
     await id('desk-reading').waitFor({state:'detached'})
     await page.unroute(endpoint)
   }
   await page.setViewportSize({width:1440,height:900})
   await page.goto(base+'paper')
   await id('paper-radio').waitFor({timeout:15000})
   if(!root) await id('paper-read-0').or(page.getByText('There are no stories here right now.')).or(id('paper-older')).first().waitFor({timeout:20000})
   // The headline feed can paint seconds before the queue inserts a row
   // of actions under each story. Compare identical content on both sides.
   if(!root && await id('paper-read-0').count()){
     await page.waitForFunction(()=>document.querySelector('[data-testid^="paper-queue-"],[data-testid="radio-empty"],[data-testid="radio-retry"]'),null,{timeout:20000})
   }
   await page.evaluate(()=>document.fonts.ready)
   await page.waitForTimeout(800)
   const capture=()=>page.screenshot({clip:{x:0,y:200,width:1440,height:530}})
   const before=await capture()
   await id('bar-mark').click()
   await id('menu-close').waitFor()
   await page.waitForTimeout(450)
   check(!(await capture()).equals(before),'Simplex paints over desktop Paper')
   await observeExit()
   await id('bar-mark').click()
   await page.waitForTimeout(5000)
   await checkExit()
   const after=await capture()
   const copies=await page.locator('[data-exact-leaving], [data-testid="appearance-menu"]').count()
   console.log('Paper dismissal', {copies,identical:after.equals(before)})
   check(copies===0 && after.equals(before),'desktop Paper pixels restored after Simplex dismissal')
   const cpu=await page.context().newCDPSession(page)
   for(let i=0;i<4;i++){
     await id('bar-mark').click()
     await id('appearance-menu').waitFor()
     await page.waitForTimeout(320)
     await observeExit()
     if(i===3)await cpu.send('Emulation.setCPUThrottlingRate',{rate:4})
     await id('bar-mark').click()
     await id('appearance-menu').waitFor({state:'detached'})
     await checkExit()
   }
   await cpu.send('Emulation.setCPUThrottlingRate',{rate:1})
   await cpu.detach()
   await page.setViewportSize({width:390,height:844})
 }
 await page.goto(base+'?app=1')
 await id('bar-mark').waitFor()
 const viewportMeta=await page.locator('meta[name=viewport]').getAttribute('content')
 check(['viewport-fit=cover','interactive-widget=resizes-content'].every(v=>viewportMeta.split(',').map(x=>x.trim()).includes(v)),'shell requests edge-to-edge layout and keyboard resize')
 const blades=id('bar-mark').locator('svg polygon')
 const drawing=()=>blades.evaluateAll(nodes=>nodes.map(n=>n.getAttribute('points')).join('|'))
 check(await blades.count()===3,'Simplex draws three blades')
 await page.waitForFunction(()=>{
   const blades=[...document.querySelectorAll('[data-testid=bar-mark] polygon')]
   const values=blades.map((el,i)=>{
     const style=getComputedStyle(el)
     const alpha=parseFloat(style.getPropertyValue('--blade-'+'abc'[i]))
     return Math.abs(alpha-Number(style.fillOpacity))<0.00001 ? alpha : NaN
   })
   return values.length===3 && values.every(Number.isFinite) && values.some(a=>Math.abs(a*32-Math.round(a*32))>0.0001)
 },null,{timeout:6000})
 check(true,'each moving blade uses its continuous projected opacity')
 const initial=await drawing()
 await page.waitForFunction(before=>[...document.querySelectorAll('[data-testid=bar-mark] svg polygon')].map(n=>n.getAttribute('points')).join('|')!==before,initial)
 await page.emulateMedia({reducedMotion:'reduce'})
 await page.waitForTimeout(500)
 const still=await drawing()
 await page.waitForTimeout(200)
 check(still===await drawing() && still.length>100 && !still.includes('NaN'),'reduced motion holds the projected mark still')
 // Exact 2 /exact/ at 390 × 844, dark, reduced motion, before and after opening the launcher.
 const poses=JSON.parse(fs.readFileSync(new URL('./simplex-reference.json',import.meta.url)))
 const matches=async (pose,dx=0)=>{
   const actual=(await drawing()).split('|').map(points=>points.split(/[ ,]+/).map(Number))
   return actual.length===3 && poses[pose].every((blade,i)=>actual[i].length===blade.length &&
     blade.every((v,j)=>Math.abs(actual[i][j]-v-(j%2===0?dx:0))<0.001))
 }
 check(await matches('home'),'all 46 vertices agree with the Exact 2 resting pose')
 await id('bar-mark').click()
 await page.waitForTimeout(500)
 const lensGeometry=async open=>page.waitForFunction(open=>{
   const rect=tag=>document.querySelector('[data-testid="'+tag+'"]')?.getBoundingClientRect()
   const bar=rect('bar-now'),mark=rect('bar-mark'),sheet=rect('menu-sheet')
   const near=(a,b)=>Math.abs(a-b)<1
   return near(bar.x,10)&&near(bar.width,innerWidth-20)&&near(bar.bottom,innerHeight-10)&&
     near(bar.height,!open&&rect('bar-play')?106:76)&&near(mark.x,24)&&near(mark.bottom,innerHeight-24)&&
     (!open||(near(sheet.width,bar.width)&&near(sheet.left,bar.left)&&near(sheet.height,Math.min(innerHeight-98,Math.max(522,innerHeight*.62)))&&near(sheet.bottom,bar.top-12)))
 },open)
 await lensGeometry(true)
 check(await id('signedout-banner').count()===0,'opening the tray hides the account notice')
 check(await page.getByLabel('Dismiss menu',{exact:true}).evaluate(el=>el.tabIndex<0),'outside press stays out of Tab order')
 check(true,'open Simplex preserves the lens and mark while fitting short screens')
 async function checkFieldPaint(name){
 const expected=JSON.parse(execFileSync('bun',['-e',`import {brushPaint} from "./mobile/AutoradioLab/rothko-brush.ts";import {groundTones} from "./mobile/AutoradioLab/rothko-field.ts";import theme from "./mobile/AutoradioLab/themes/${name}.json";const c=theme.colors;console.log(JSON.stringify({colors:brushPaint(c.paper+"|"+c.paper2+"|ground",c).coats.map(x=>x.tint),opacity:groundTones(c).veil}))`],{cwd:path.resolve(import.meta.dirname,"../..")}))
 await page.waitForFunction(expected=>{
   const colors=[...document.querySelectorAll('[data-testid=page-field] > *')].map(el=>getComputedStyle(el).backgroundColor)
   const css=expected.colors.map(hex=>'rgb('+hex.slice(1).match(/../g).map(x=>parseInt(x,16)).join(', ')+')')
   const fillAlpha=s=>{const m=s.match(/^rgba\([^,]+,[^,]+,[^,]+,\s*([^)]+)\)$/);return m?Number(m[1]):1}
   return JSON.stringify(colors)===JSON.stringify(css)&&['veil-bar','veil-launcher-layer'].every(tag=>{
     const contour=document.querySelector('[data-testid='+tag+'] [data-testid=field-contour]')
     const coats=contour?[...contour.querySelectorAll(':scope > path')]:[]
     return contour?.tagName?.toLowerCase()==='svg'&&contour.querySelectorAll('svg').length===0&&
       coats.length===expected.opacity.length&&expected.opacity.every((v,i)=>Math.abs(v-fillAlpha(getComputedStyle(coats[i]).fill))<0.005)
   })
 },expected,{timeout:5000})
 console.log('ok',name,'page colors and all 22 veil opacities match Exact 2')
 }
 await checkFieldPaint('rothko')
 check(await id('onair-field').evaluate(el=>getComputedStyle(el).willChange==='auto'),'ordinary cards keep default compositing')
 for(const tag of ['veil-bar','veil-launcher-layer']){
   await page.waitForFunction(tag=>document.querySelectorAll('[data-testid="'+tag+'"] path').length===11,tag)
   check(await id(tag).evaluate(el=>getComputedStyle(el).willChange==='opacity'),tag+' composites its coats together')
   check(await id(tag).getByTestId('field-strokes').count()===1,tag+' uses the eleven-coat veil and clipped wash')
 }
 check(await id('bar-mark').evaluate(b=>b.getBoundingClientRect().top>=document.querySelector('[data-testid=menu-sheet]').getBoundingClientRect().bottom),'tray leaves the moving mark visible')
 check(await matches('menu'),'all 46 vertices agree with the Exact 2 tray pose')
 await page.evaluate(()=>{
   window.trayExit=new Promise(resolve=>document.addEventListener('transitionstart',function observe(e){
     if(e.target.dataset.testid!=='appearance-menu'||e.propertyName!=='opacity'||!e.target.inert)return
     document.removeEventListener('transitionstart',observe,true)
     resolve([e.target.inert,e.target.getAttribute('aria-hidden'),getComputedStyle(e.target).transitionDuration])
   },true))
 })
 await observeExit()
 await page.keyboard.press('Escape')
 await id('appearance-menu').waitFor({state:'hidden'})
 await checkExit()
 check(await page.evaluate(async()=>{
   const out=await Promise.race([window.trayExit,new Promise(resolve=>setTimeout(()=>resolve(null),500))])
   return out && out[0] && out[1]==='true' && out[2]==='0.12s' && document.activeElement?.dataset.testid==='bar-mark'
 }),'reduced-motion dismissal fades an inert tray and restores the mark')
 async function checkReversal(rise){
 const reversal=await id('bar-mark').evaluate(async (mark,rise)=>{
   const frame=()=>new Promise(requestAnimationFrame)
   const notice=!!document.querySelector('[data-testid=signedout-banner]')
   const indicator=()=>!!document.querySelector('[data-testid=page-indicator]')
   if(indicator()!==!!document.querySelector('[data-testid=bar-play]'))return false
   mark.click()
   await frame();await frame()
   const sheet=document.querySelector('[data-testid=appearance-menu]')
   const alpha=()=>Number(getComputedStyle(sheet).opacity)
   const motion=()=>sheet.getAnimations().find(a=>a.transitionProperty==='opacity')
   const enter=motion()
   if(!enter||getComputedStyle(sheet).transitionDuration!==(rise?'0.26s':'0.16s'))return false
   enter.pause();enter.currentTime=rise?25:60
   const start=alpha()
   // A reversed transition can finish before the next frame. Inspect
   // the committed CSS transition before advancing the animation clock.
   mark.click();await Promise.resolve()
   const exit=motion()
   if(!exit||getComputedStyle(sheet).transitionDuration!==(rise?'0.2s':'0.12s')||getComputedStyle(sheet).transitionTimingFunction!=='ease-in'||!sheet.inert||start<=0||start>=1||!document.querySelector('[data-testid=ask-draft]')||indicator()!==!!document.querySelector('[data-testid=bar-play]')||notice!==!!document.querySelector('[data-testid=signedout-banner]'))return false
   const from=Number(exit.effect.getKeyframes()[0].opacity)
   exit.pause();exit.currentTime=exit.effect.getTiming().duration/2
   const mid=alpha()
   mark.click();await Promise.resolve()
   const back=motion()
   return !sheet.inert && back && mid>0 && mid<start && Math.abs(from-start)<0.01 &&
     Math.abs(Number(back.effect.getKeyframes()[0].opacity)-mid)<0.01
 },rise)
 check(reversal,'interrupted '+(rise?'rise':'fade')+' reverses from displayed opacity and restores the bar immediately')
 await page.waitForTimeout(rise?750:320)
 if(rise){
   // Exact 2 tTray uses the full sine. The reduced-motion reference
   // tStill rounds its horizontal offset to 0.1039 in a 512-unit box.
   const dx=256*(0.12*Math.sin(2.0943951)-0.1039)
   check(await matches('menu',dx),'full motion reaches the Exact 2 tray pose')
   const held=await drawing()
   const frames=await page.evaluate(async()=>{
     // Use the original scheduler for the probe so only app calls count.
     const raf=window.requestAnimationFrame
     let count=0
     window.requestAnimationFrame=cb=>{count++;return raf.call(window,cb)}
     try{for(let i=0;i<16;i++)await new Promise(resolve=>raf.call(window,resolve))}
     finally{window.requestAnimationFrame=raf}
     return count
   })
   check(frames===0&&held===await drawing(),'stationary Simplex tray stops continuous frame requests')
 }
 if(rise)await id('bar-mark').evaluate(mark=>{
   const drawing=()=>[...mark.querySelectorAll('polygon')].map(el=>el.getAttribute('points')).join('|')
   window.closeBlades=new Promise(resolve=>{
     document.addEventListener('keydown',()=>{
       const start=performance.now(), first=drawing(), poses=new Set()
       function sample(){
         const elapsed=performance.now()-start
         if(elapsed>=380)return resolve({first,count:poses.size})
         const points=drawing()
         if(points!==first)poses.add(points)
         requestAnimationFrame(sample)
       }
       requestAnimationFrame(sample)
     },{capture:true,once:true})
   })
 })
 const beforeClose=await drawing()
 await page.keyboard.press('Escape')
 await id('appearance-menu').waitFor({state:'hidden'})
 if(rise){
   const closing=await page.evaluate(()=>window.closeBlades)
   check(closing.first===beforeClose&&closing.count>=2,'close moves through distinct poses from the held drawing within 380 ms')
   await page.waitForTimeout(550)
   const awake=await drawing()
   await page.waitForTimeout(250)
   check(awake!==await drawing(),'closing the settled tray resumes the idle phrase')
 }
 }
 await checkReversal(false)
 await id('bar-mark').click()
 await page.waitForFunction(()=>document.activeElement?.dataset.testid==='menu-close')
 await id('menu-settings').focus()
 await id('bar-mark').evaluate(async mark=>{
   mark.click()
   await new Promise(requestAnimationFrame)
   if(!document.querySelector('[data-testid=appearance-menu]')?.inert)throw Error('tray did not enter fade')
   mark.click()
 })
 await page.waitForFunction(()=>document.activeElement?.dataset.testid==='menu-close')
 await page.waitForTimeout(220)
 check(await id('launcher-first').isVisible(),'reopening during a fade cancels retirement')
 await page.keyboard.press('Escape')
 await id('appearance-menu').waitFor({state:'hidden'})
 await page.emulateMedia({reducedMotion:'no-preference'})
 if(!await page.evaluate(()=>document.documentElement.hasAttribute('data-slow'))) await checkReversal(true)
 // Force layout in one turn before ResizeObserver can return a new contour.
 await page.waitForFunction(()=>document.querySelector('[data-testid=onair-field] [data-testid=field-strokes]'))
 check(await id('onair-field').evaluate(field=>{
   const card=field.parentElement, style=card.style.cssText
   const original=field.getBoundingClientRect()
   const svg=field.querySelector('[data-testid=field-contour]'), wash=field.querySelector('[data-testid=field-strokes]')
   const bloom=card.querySelector('[data-testid=onair-bloom] [data-testid=field-contour]')
   const bleed=-parseFloat(getComputedStyle(svg).left)
   const pictures=[...wash.children]
   const geometry=()=>pictures.map(pic=>{
     const {x,y,width,height}=pic.getBoundingClientRect()
     return [x,y,width,height]
   })
   const settled=JSON.stringify(geometry())
   const saved=pictures.map(pic=>pic.style.cssText)
   try {
     for(const pic of pictures){
       pic.style.setProperty('min-width','0','important')
       pic.style.setProperty('min-height','0','important')
     }
     if(JSON.stringify(geometry())!==settled)return false
   } finally {pictures.forEach((pic,i)=>{pic.style.cssText=saved[i]})}
   try {
     card.style.setProperty('width',original.width-48+'px','important')
     if(Math.abs(svg.getBoundingClientRect().width-field.getBoundingClientRect().width-2*bleed)>1)return false
     card.style.setProperty('width',original.width+96+'px','important')
     card.style.setProperty('height',original.height+120+'px','important')
     const box=field.getBoundingClientRect()
     return box.width-original.width>90 && box.height-original.height>110 &&
       wash.children.length===3 && [...wash.children].every(pic=>{
         const r=pic.getBoundingClientRect()
         return r.left<=box.left && r.top<=box.top && r.right>=box.right && r.bottom>=box.bottom
       }) &&
       [svg,wash,bloom].every(layer=>{
         const rect=layer.getBoundingClientRect()
         return Math.abs(rect.width-box.width-2*bleed)<1 && Math.abs(rect.height-box.height-2*bleed)<1
       })
   } finally {card.style.cssText=style}
 }),'contour, three brush pictures and playback overlay follow both axes before remeasurement')
 const originalSize=page.viewportSize()
 const waitForField = () => page.waitForFunction(()=>{
     const field=document.querySelector('[data-testid=onair-field]')
     if(!field || field.querySelectorAll('path').length!==9) return false
     const contour=field.querySelector('[data-testid=field-contour]'), wash=field.querySelector('[data-testid=field-strokes]')
     if(!contour || contour.tagName.toLowerCase()!=='svg') return false
     const bleed=-parseFloat(getComputedStyle(contour).left), rect=field.getBoundingClientRect()
     return wash && getComputedStyle(wash).clipPath.startsWith('polygon(') &&
       [...wash.children].length===3 && [...wash.children].every((el,i)=>el.getAttribute('mask')?.includes('/assets/brush/'+['pigment','light','dark'][i]+'.') && getComputedStyle(el).color!=='rgb(0, 0, 0)') &&
       Math.abs(contour.getBoundingClientRect().width-rect.width-2*bleed)<1 &&
       Math.abs(contour.getBoundingClientRect().height-rect.height-2*bleed)<1 &&
       contour.getAttribute('viewBox')==='0 0 4096 4096'
   })
 // clientWidth/clientHeight round away the fraction before the four-point ceiling.
 const onairPaths=()=>id('onair-field').evaluate(el=>[...el.querySelectorAll('path')].map(p=>p.getAttribute('d')))
 const probeSize=async (w,h,prev)=>{
   const tag=await page.addStyleTag({content:`[data-testid="onair-field"]{width:${w}px!important;height:${h}px!important}`})
   try {
     await waitForField()
     if(prev) await page.waitForFunction(old=>JSON.stringify([...document.querySelectorAll('[data-testid=onair-field] path')].map(p=>p.getAttribute('d')))!==old,prev)
     await page.evaluate(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))))
     return JSON.stringify(await onairPaths())
   } finally { await tag.evaluate(el=>el.remove()) }
 }
 const initialPaths=JSON.stringify(await onairPaths())
 const exact320=await probeSize(320,480,initialPaths)
 const fractionalPaths=await probeSize(320.25,480.25,exact320)
 const exact324=await probeSize(324,484)
 check(fractionalPaths!==exact320 && fractionalPaths===exact324,'fractional field rounds up on both axes like Exact 2')
 for(const width of [320,390,1280]){
   await page.setViewportSize({width,height:812})
   await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))))
   await waitForField()
   check(await id('radio-title').evaluate(title=>{
     const row=title.parentElement.parentElement
     const r=row.getBoundingClientRect(), parent=row.parentElement.getBoundingClientRect()
     return title.textContent.trim()==='AUTORADIO' && /(^|, )?(ui-serif|Georgia|serif)($|,)/.test(getComputedStyle(title).fontFamily) &&
       r.width>0 && r.left>=parent.left-1 && r.right<=parent.right+1
   }), 'masthead fits radio column at '+width)
   await page.waitForFunction(()=>{
     const banner=document.querySelector('[data-testid=signedout-banner]')
     const paint=banner?.querySelector('[data-testid=notice-field] [data-testid=field-contour]')
     const radio=document.querySelector('[data-testid=radio-page]')
     return paint && paint.querySelectorAll('path').length===9 &&
       getComputedStyle(banner).backgroundColor==='rgba(0, 0, 0, 0)' &&
       (innerWidth>=840 ? radio.getBoundingClientRect().bottom<=innerHeight-120 : Math.abs(radio.getBoundingClientRect().bottom-innerHeight)<1) &&
       parseFloat(getComputedStyle(radio.firstElementChild).paddingBottom)>=innerHeight-banner.getBoundingClientRect().top
   })
   const dims=await id('notice-field').evaluate(el=>{
     const {width,height}=el.getBoundingClientRect()
     return [width,height].map(x=>Math.ceil(x/4)*4).join('x')
   })
   const ground=JSON.parse(execFileSync('bun',['-e',`import {groundPaint} from "./mobile/AutoradioLab/rothko-field.ts";const g=groundPaint("Sign in to ask Autoradio.|${dims}");const scale=(d,w,h)=>{const sx=4096/Math.max(1,w),sy=4096/Math.max(1,h);let px=0,py=0,ox=0,oy=0,a=0;return d.replace(/-?[0-9]+(?:\\.[0-9]+)?/g,t=>{const v=Number(t);if(a===0){a=1;px+=v;const n=Math.round(px*sx*1000);const r=n-ox;ox=n;return String(r/1000)}a=0;py+=v;const n=Math.round(py*sy*1000);const r=n-oy;oy=n;return String(r/1000)})};console.log(JSON.stringify({paths:g.coats.map(c=>scale(c.d,g.fullWidth,g.fullHeight)),view:"0 0 4096 4096"}))`],{cwd:path.resolve(import.meta.dirname,'../..')}))
   await page.waitForFunction(g=>{
     const contour=document.querySelector('[data-testid=notice-field] [data-testid=field-contour]')
     const paths=contour?[...contour.querySelectorAll(':scope > path')]:[]
     return contour?.tagName?.toLowerCase()==='svg' && contour.getAttribute('viewBox')===g.view &&
       paths.length===g.paths.length &&
       JSON.stringify(paths.map(p=>p.getAttribute('d')))===JSON.stringify(g.paths)
   },ground)
   check(true,'signed-out card matches Exact 2 paths and view box over full-height Radio at '+width)
   await lensGeometry(false)
   check(await id('bar-mark').evaluate(button=>{
     const r=button.getBoundingClientRect(), mark=button.firstElementChild.getBoundingClientRect()
     return Math.abs(r.left+r.width/2-mark.left-mark.width/2)<1 && Math.abs(r.top+r.height/2-mark.top-mark.height/2)<1
   }), 'Simplex mark stays centered at '+width)
 }
 await page.setViewportSize(originalSize)
 const reserved=await id('radio-page').evaluate(el=>parseFloat(getComputedStyle(el.firstElementChild).paddingBottom))
 await id('signedout-dismiss').press('Enter')
 await page.waitForFunction(()=>document.activeElement?.dataset.testid==='bar-mark')
 await page.waitForFunction(h=>{
   const radio=document.querySelector('[data-testid=radio-page]')
   return Math.abs(radio.getBoundingClientRect().bottom-innerHeight)<1 &&
     parseFloat(getComputedStyle(radio.firstElementChild).paddingBottom)<h
 },reserved)
 check(await id('signedout-banner').count()===0,'dismissing the reminder returns the reserved space')
 // Isolate tint coverage from the mask's own transparent edges.
 for(const [width,height] of [[120,40],[40,120]]){
   await page.evaluate(({width,height})=>{
     const host=document.createElement('div')
     host.dataset.testid='field-strokes'
     host.id='extent-probe'
     host.style.cssText='position:fixed;top:0;left:0;z-index:99999;background:white;width:'+width+'px;height:'+height+'px'
     const ink=document.querySelector('[data-testid=onair-field] [data-testid=field-strokes] svg').cloneNode(true)
     ink.style.cssText+=';inset:0;width:100%;height:100%;color:red;mask:linear-gradient(black,black)'
     host.append(ink)
     document.body.append(host)
   },{width,height})
   const png=await page.screenshot({clip:{x:0,y:0,width,height}})
   const covered=await page.evaluate(async data=>{
     document.getElementById('extent-probe').remove()
     const img=new Image()
     img.src='data:image/png;base64,'+data
     await img.decode()
     const canvas=document.createElement('canvas')
     canvas.width=img.width
     canvas.height=img.height
     const ctx=canvas.getContext('2d')
     ctx.drawImage(img,0,0)
     return [2, img.width-3].every(x=>[2,img.height-3].every(y=>{
       const [r,g,b]=ctx.getImageData(x,y,1,1).data
       return r>245 && g<10 && b<10
     }))
   },png.toString('base64'))
   check(covered,'template paints all corners at '+width+'x'+height)
 }
 const brushes=()=>page.waitForFunction(prefix=>{
   const layers=[...document.querySelectorAll('[data-testid=page-field] > svg')]
   return layers.length===3 && layers.every((el,i)=>el.getAttribute('mask')?.includes(prefix+'assets/brush/'+['block','light','dark'][i]+'.') && getComputedStyle(el).backgroundColor===getComputedStyle(el).color)
 },prefix)
 await brushes()
 const timings=[]
 for(let n=0;n<5;n++){
   // Measure inside the page. A round trip to the test runner between
   // the click and the frame callbacks includes unrelated host scheduling.
   await id('bar-mark').evaluate(el=>el.addEventListener('click',()=>{
     const start=performance.now()
     window.simplexFrames=new Promise(resolve=>{
       let frames=0
       function sample(){
         const sheet=document.querySelector('[data-testid="appearance-menu"]')
         const ready=sheet && !sheet.inert && sheet.getBoundingClientRect().height>0 &&
           getComputedStyle(sheet).visibility==='visible' && Number(getComputedStyle(sheet).opacity)>0
         frames=ready?frames+1:0
         const elapsed=Math.round(performance.now()-start)
         if(frames===2||elapsed>3500)resolve(elapsed)
         else requestAnimationFrame(sample)
       }
       requestAnimationFrame(sample)
     })
   },{once:true,capture:true}))
   await id('bar-mark').click()
   await id('appearance-menu').waitFor()
   timings.push(await page.evaluate(()=>window.simplexFrames))
   await page.waitForFunction(()=>document.activeElement?.dataset.testid==='menu-close')
   if(n===0){
     await page.evaluate(()=>document.activeElement.blur())
     check(await page.evaluate(()=>document.activeElement===document.body),'Escape starts without a focused tray control')
     await page.keyboard.press('Escape')
     await id('appearance-menu').waitFor({state:'hidden'})
   } else if(n===1){
     await page.mouse.click(5,5)
     await id('appearance-menu').waitFor({state:'hidden'})
   } else {
     await id('menu-close').click()
   }
   await page.waitForFunction(()=>document.activeElement?.dataset.testid==='bar-mark')
 }
 console.log('click to two frames ms',timings)
 check(timings.sort((a,b)=>a-b)[2]<200,'Simplex median below 200ms')
 await id('bar-mark').click()
 check(await page.locator('main').evaluate(el=>el.inert),'Simplex makes the page behind the bar inert')
 await id('bar-mark').click({timeout:2000})
 await id('appearance-menu').waitFor({state:'hidden'})
 check(await id('bar-mark').evaluate(el=>document.activeElement===el),'Simplex toggles closed from its own mark')
 await id('bar-mark').click()
 check(await id('launcher-first').locator('button svg, a svg').count()===9,'Simplex opens the nine destination grid')
 await page.waitForFunction(()=>document.querySelectorAll('[data-testid=launcher-grid] [data-testid=launcher-grid-field] path').length>=9)
 check(await id('launcher-grid-field').locator('path').count()===9,'grid has its own measured contour')
 check(await id('menu-close').evaluate(el=>el.innerText.trim()==='' && el.clientHeight>=44),'launcher handle dismisses without a Settings header')
 await page.setViewportSize({width:320,height:568})
 await lensGeometry(true)
 check(await id('launcher-dock').evaluate(el=>el.getBoundingClientRect().bottom<=innerHeight && !el.closest('[data-testid=launcher-scroll]')),'launcher dock stays below the scroller on short screens')
 check(await id('launcher-dock').evaluate(el=>{
   const max=el.scrollWidth-el.clientWidth
   el.querySelector('button[aria-label="Textures"]').scrollIntoView({inline:'center'})
   const last=el.querySelector('button[aria-label="Textures"]').getBoundingClientRect()
   return max>0 && last.right<=innerWidth && last.left>=0 && last.width>=44
 }),'narrow dock scrolls to Textures without overflowing the page')
 await page.waitForFunction(()=>{const s=document.querySelector('[data-testid=launcher-scroll]');return s.scrollHeight<=s.clientHeight+1})
 await id('launcher-search').focus()
 await page.evaluate(()=>{
   Object.defineProperty(visualViewport,'height',{configurable:true,value:innerHeight-278})
   visualViewport.dispatchEvent(new Event('resize'))
 })
 await id('launcher-dock').waitFor({state:'hidden'})
 for(const name of ['launcher-search','bar-now']){
   assert.ok(await id(name).evaluate(el=>{const r=el.getBoundingClientRect();return r.top>=0 && r.bottom<=visualViewport.height && r.height>=40}),name)
 }
 await page.evaluate(()=>{delete visualViewport.height;visualViewport.dispatchEvent(new Event('resize'))})
 await id('launcher-dock').waitFor()
 await id('launcher-dock').evaluate(el=>el.scrollLeft=0)
 await page.setViewportSize({width:390,height:667})
 // Both sizes fit. Wait for Exact to replace compact padding before
 // measuring horizontal movement, or resize itself contributes 10px.
 await lensGeometry(true)
 await page.waitForFunction(()=>{const s=document.querySelector('[data-testid=launcher-scroll]');return s.scrollHeight<=s.clientHeight+1})
 for(const name of ['launcher-next','launcher-previous','launcher-position','dock-next','dock-previous'])
   assert.equal(await id(name).count(),0)
 const swipeStrip=async (name,dir)=>{
   const strip=id(name)
   assert.equal(await strip.evaluate(el=>getComputedStyle(el).overflowX),'auto')
   const other=id(name==='launcher-pages'?'launcher-dock':'launcher-pages')
   const before=await other.evaluate(el=>el.scrollLeft)
   const x=(await id('launcher-search').boundingBox()).x
   await strip.hover()
   await page.mouse.wheel(dir*600,0)
   await page.waitForFunction(({name,dir})=>{
     const el=document.querySelector('[data-testid="'+name+'"]')
     return dir>0 ? el.scrollLeft>100 : Math.abs(el.scrollLeft)<2
   },{name,dir})
   assert.equal(await other.evaluate(el=>el.scrollLeft),before)
   assert.equal((await id('launcher-search').boundingBox()).x,x)
 }
 await swipeStrip('launcher-dock',1)
 await swipeStrip('launcher-dock',-1)
 await page.setViewportSize(originalSize)
 // Exact 2 at 390 by 844, default Rothko. Read actual undercoat, halo and body.
 const expectedTiles=[
   ['radio:', ['56, 10, 0','102, 55, 33','76, 21, 0']],
   ['paper:front', ['56, 9, 0','101, 51, 36','87, 21, 0']],
   ['textures:', ['59, 8, 0','90, 50, 42','91, 22, 1']]
 ]
 for(const [address,colors] of expectedTiles){
   const tile=id('dock-field-'+address)
   await tile.locator('path').first().waitFor({state:'attached'})
   check(await tile.evaluate((el,colors)=>{
     const paths=[...el.querySelectorAll('path')]
     const wash=el.querySelector('[data-testid=field-strokes]')
     const fillRgb=p=>{const m=getComputedStyle(p).fill.match(/^rgba?\((\d+,\s*\d+,\s*\d+)/);return m?m[1]:''}
     const fillAlpha=p=>{const m=getComputedStyle(p).fill.match(/^rgba\([^,]+,[^,]+,[^,]+,\s*([^)]+)\)$/);return m?Number(m[1]):1}
     return el.clientHeight===52 && paths.length===4 && paths.every((p,i)=>fillRgb(p)===colors[Math.min(i,2)]) &&
       paths.slice(0,3).every(p=>{const a=fillAlpha(p);return a>0 && a<1}) &&
       getComputedStyle(paths[3]).fill==='rgb('+colors[2]+')' && getComputedStyle(paths[3].parentElement).opacity==='1' && wash?.children.length===3 && getComputedStyle(wash).clipPath.startsWith('polygon(')
   },colors),'Exact 2 dock colors, opaque body and clipped strokes '+address)
 }
 await id('launcher-first').getByTestId('menu-settings').waitFor()
 for(const app of ['Shows','Mail','Files','Imported documents','My notebook','Settings','Choir Desk'])assert.equal(await id('launcher-dock').getByRole('button',{name:app,exact:true}).count(),1)
 await swipeStrip('launcher-pages',1)
 await id('launcher-second').getByTestId('menu-choir-desk').waitFor()
 assert.equal(await id('launcher-second').getByRole('button').count(),1)
 for(const tag of ['menu-sheet','launcher-scroll']){
   check(await id(tag).evaluate(el=>{
     const search=el.querySelector('[data-testid="launcher-search"]')
     const x=search.getBoundingClientRect().x
     el.scrollLeft=120
     return el.scrollLeft===0 && x===search.getBoundingClientRect().x
   }),tag+' holds search still while app pages swipe')
 }
 for(const name of ['Takes','Computers','Activity','Library'])assert.equal(await id('dock-open-'+name).count(),0)
 await swipeStrip('launcher-pages',-1)
 await page.waitForFunction(()=>document.querySelector('[data-testid=launcher-pages]').scrollLeft<2)
 await page.keyboard.press('Escape')
 await id('bar-mark').click()
 // The live archive ranks even nonsense queries. Test the empty result
 // with the offline fixture and compare live search to its actual response.
 const archiveReply=page.waitForResponse(r=>new URL(r.url()).pathname==='/api/platform/retrieval/search'&&new URL(r.url()).searchParams.get('q')==='zzzz-unmatched-28',{timeout:15000})
 await id('launcher-search').fill('zzzz-unmatched-28')
 const searchResponse=await archiveReply
 assert.equal(searchResponse.status(),200)
 const results=(await searchResponse.json()).results||[]
 if(root || !results.length)await id('launcher-nohits').waitFor()
 else {
   const title=results.find(row=>row.route_path?.startsWith('/pub/texture/')&&row.title)?.title
   assert.ok(title)
   await id('launcher-hit').filter({hasText:title.replace(/\s+/g,' ').trim()}).first().waitFor()
 }
 await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve()))))
 check(await id('launcher-search').evaluate(el=>el===document.activeElement),'typing into a newly opened launcher keeps search focus')
 await id('launcher-clear').click()
 assert.equal(await id('launcher-search').inputValue(),'')
 await id('launcher-grid').waitFor()
 assert.ok(await id('launcher-search').evaluate(el=>document.activeElement!==el))
 assert.equal(await id('launcher-clear').count(),0)
 await id('menu-settings').click()
 await id('settings-page').waitFor()
 // Each Settings row needs the ground's distinct rim and body inks.
 const paintedRows=async(names,horizontal=false)=>{
   let edge,prior
   for(const name of names){
     await page.waitForFunction(name=>document.querySelector('[data-testid="'+name+'"]')?.hasAttribute('data-rothko'),name)
     const metrics=await id(name).evaluate((el,horizontal)=>{
       const style=getComputedStyle(el),r=el.getBoundingClientRect()
       const source=decodeURIComponent(style.borderImageSource)
       return {inks:new Set([...source.matchAll(/<path fill="([^"]+)"/g)].map(match=>match[1])).size,
         path:source.match(/ d="([^"]+)"/)?.[1],outset:parseFloat(style.borderImageOutset),
         start:horizontal?r.left:r.top,end:horizontal?r.right:r.bottom}
     },horizontal)
     assert.ok(metrics.inks>=2&&metrics.outset>0&&metrics.path,name+' has a projecting undercoat and body')
     if(edge!==undefined)assert.ok(Math.abs(edge-metrics.start)<1,name+' meets its neighbor')
     assert.ok(metrics.path!==prior,name+' has its own contour')
     prior=metrics.path
     edge=metrics.end
   }
 }
 await paintedRows(['account-open','settings-appearance','voice-menu'])
 if(root){
   await id('account-open').click()
   await paintedRows(['account-login','registration-mail','recover-mail'])
   assert.ok(await id('account-login').isDisabled())
   await id('settings-back').click()
 }
 await id('voice-menu').click()
 await id('voice-heart').waitFor()
 const voices=await id('voices-field').locator('button').evaluateAll(nodes=>nodes.map(n=>n.dataset.testid))
 assert.ok(voices.length>1)
 await paintedRows(voices)
 await id('settings-back').click()
 await id('settings-appearance').click()
 await id('mode-dark').click()
 const previewPaper=name=>id('theme-'+name).evaluate(el=>getComputedStyle(el).getPropertyValue('--sample-paper').trim())
 assert.ok(await previewPaper('default'))
 assert.equal(await previewPaper('default'),await previewPaper('rothko'))
 const previewBody=name=>id('theme-'+name).evaluate(el=>getComputedStyle(el).getPropertyValue('--sample-paper2').trim())
 assert.ok(await previewBody('default'))
 assert.equal(await previewBody('default'),await previewBody('rothko'))
 const signal=()=>id('theme-signal').evaluate(el=>getComputedStyle(el).borderImageSource)
 await page.waitForFunction(()=>document.querySelector('[data-testid=theme-signal]')?.hasAttribute('data-rothko'))
 await paintedRows(['mode-system','mode-light','mode-dark'],true)
 await paintedRows(['theme-default','theme-rothko','theme-rothko-daylight','theme-newsprint'])
 const darkSignal=await signal()
 await id('mode-light').click()
 await page.waitForFunction(old=>getComputedStyle(document.querySelector('[data-testid=theme-signal]')).borderImageSource!==old,darkSignal)
 await id('mode-system').click()
 await id('theme-rothko-daylight').click()
 await id('settings-back').click()
 await id('launcher-back').click()
 await id('menu-close').click()
 await id('menu-sheet').waitFor({state:'detached'})
 assert.ok(await id('bar-mark').evaluate(el=>el===document.activeElement))
 await id('bar-mark').click()
 await page.waitForFunction(()=>['rgb(220, 198, 124)','rgb(234, 206, 124)','rgb(233, 202, 118)'].every((ink,i)=>{
   const body=[...document.querySelectorAll('[data-testid^="dock-field-"]')[i]?.querySelectorAll('path')??[]].at(-1)
   return body && getComputedStyle(body).fill===ink
 }))
 await checkFieldPaint('rothko-daylight')
 check(await id('launcher-dock').getByTestId('field-strokes').count()>=10,'Daylight repaints all dock fields and washes')
 await id('menu-settings').click()
 await id('settings-page').waitFor()
 await id('settings-appearance').click()
 const paper=()=>id('theme-root').evaluate(el=>getComputedStyle(el).backgroundColor)
 const names=['default','rothko','rothko-daylight','lantern','chrome-pastel','gzhel','signal','liquid-metal','depth','newsprint']
 for(const name of names){
   await id('theme-'+name).click()
   const doc=JSON.parse(fs.readFileSync(new URL('../AutoradioLab/themes/'+(name==='default'?'rothko':name)+'.json',import.meta.url)))
   for(const mode of ['dark','light']){
     await id('mode-'+mode).click()
     const c=doc.colors.paper
     const expected=typeof c==='string'?c:c[mode]
     await page.waitForFunction(hex=>{const e=document.createElement('div');e.style.color=hex;return getComputedStyle(document.querySelector('[data-testid=theme-root]')).backgroundColor===e.style.color},expected)
   }
   const stack=async locator=>locator.evaluate((el,expected)=>{
     const css=document.createElement('span').style
     css.fontFamily=expected
     return !!css.fontFamily && getComputedStyle(el).fontFamily===css.fontFamily
   },doc.type.read.startsWith('system-ui')?"ui-serif, 'Iowan Old Style', Charter, Georgia, serif":doc.type.read.trim())
   check(await id('radio-title').evaluate(el=>el.textContent==='AUTORADIO'&&getComputedStyle(el).fontFamily.includes('ui-serif')),name+' serif masthead')
   const heading=id('radio-onair-title').or(id('radio-no-overlap')).or(id('radio-empty'))
   await heading.waitFor({timeout:20000})
   if(await id('radio-empty').count()) throw Error('Public front failed')
   if(name!=='default') {
     const card=id('theme-'+name)
     await page.waitForFunction(id=>{const e=document.querySelector('[data-testid="theme-'+id+'"]');return e?.hasAttribute('data-rothko')&&getComputedStyle(e).borderImageSource!=='none'&&getComputedStyle(e).boxShadow==='none'},name)
     check(await card.evaluate(el=>getComputedStyle(el).fontFamily.includes('system-ui')),name+' palette labels use system type')
     await card.click()
   }
   await id('onair-field').getByTestId('field-contour').waitFor()
   const pigment=typeof doc.colors.paper2==='string'?doc.colors.paper2:doc.colors.paper2.light
   await page.waitForFunction(hex=>{
     const sample=document.createElement('span')
     sample.style.color=hex
     return [...document.querySelectorAll('[data-testid=onair-field] path')].some(el=>getComputedStyle(el).fill===sample.style.color)
   },pigment)
   check((await id('radio-no-overlap').count() || await stack(heading)) && await id('theme-root').evaluate(el=>getComputedStyle(el).fontFamily.includes('system-ui')),name+' reading family is scoped to content')

   check(await id('theme-'+name).getAttribute('aria-pressed')==='true',name+' selected in both modes')
 }
 await id('mode-system').click()
 const light=await paper()
 await page.emulateMedia({colorScheme:'dark'})
 await page.waitForFunction(c=>getComputedStyle(document.querySelector('[data-testid=theme-root]')).backgroundColor!==c,light)
 const dark=await paper()
 await page.reload()
 await id('bar-mark').waitFor()
 await id('bar-mark').click()
 await id('menu-settings').click()
 await id('settings-page').waitFor()
 await id('settings-appearance').click()
 check(await paper()===dark && (await id('theme-name').innerText()).includes('Newsprint'),'OS scheme and persisted choice')
 check(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'mobile width')
 await id('onair-field').getByTestId('field-contour').waitFor()
 await id('theme-rothko').click()
 await id('menu-close').click()
 await brushes()
 await page.reload()
 await brushes()
 await id('bar-mark').click()
 await id('menu-settings').click()
 await id('settings-page').waitFor()
 await id('settings-appearance').click()
 check(await id('theme-name').innerText().then(name=>name.includes('Rothko')),'Rothko brushes return after Newsprint and reload')
 await id("menu-close").click()
 if(!root) {
   // A public revision can change mid-check. Compare the stable route.
   page.setDefaultTimeout(20000)
   await id('radio-onair-cta').or(id('radio-no-overlap')).or(id('radio-empty')).waitFor()
   if(await id('radio-empty').count()) throw Error('Public front failed')
   if(await id('radio-no-overlap').count()) {
     console.log('SKIP public reader journey (empty front)')
   } else {
     await id('radio-onair-cta').click()
     await id('reader-title').waitFor()
     check(await id('reader-larger').count()===0,'no extra text size controls')
     const address=new URL(page.url())
     check(address.pathname.startsWith('/pub/texture/') && !address.pathname.includes('/exact3'),'public story address')
     await id('reader-menu').click()
     await id('reader-menu-share').click()
     await id('reader-share-sheet').waitFor()
     await id('reader-copy-link').waitFor()
     await id('reader-share-close').click()
     check(await id('reader-copy-link').count()===0,'public Reader share menu dismisses')
     await page.reload()
     await id('reader-title').waitFor()
     check(page.url()===address.href,'same public story after reload')
     await id('reader-close').click()
     await id('radio-onair-cta').waitFor()
     check(new URL(page.url()).pathname===prefix,'back to public radio')
     await id('bar-mark').click()
     await id('menu-paper').click()
     await id('paper-read-0').waitFor()
     check(new URL(page.url()).pathname===prefix+'paper','public front address')
     await page.reload()
     await id('paper-read-0').waitFor()
     await id('paper-field-0').getByTestId('field-contour').waitFor()
     check(await id('paper-sections').evaluate(el=>el.scrollWidth>el.clientWidth && new Set([...el.querySelectorAll('button')].map(b=>b.offsetTop)).size===1),'one scrolling section row')
     const choice = page.locator('[data-testid^="section-"]:not([data-testid="section-front"])').first()
     if(await choice.count()) {
       const code=(await choice.getAttribute('data-testid')).slice('section-'.length)
       const reply=page.waitForResponse(r=>new URL(r.url()).pathname==='/api/platform/publications/front' && new URL(r.url()).searchParams.get('section')===code)
       await choice.click()
       check((await reply).ok() && new URL(page.url()).searchParams.get('section')===code,'public section address and response')
       await id('section-front').click()
       await id('paper-read-0').waitFor()
       check(!new URL(page.url()).searchParams.has('section'),'return to unfiltered front')
     } else console.log('SKIP no advertised sections')
     await id('paper-radio').click()
     await id('radio-onair-cta').waitFor()
     check(new URL(page.url()).pathname===prefix,'reloaded front returns to radio')
   }
 }
 if(root){
   // A populated child list used to resize its observed parent in the same delivery.
   const stories=Array.from({length:18},(_,i)=>({
     title:'Report '+i,dek:'Queue fixture',latest_revision:1,
     route:{bare:'/pub/texture/test-'+i,permalink:'/pub/texture/test-'+i+'/v1'}
   }))
   const populated=r=>r.fulfill({json:r.request().url().includes('clips')?{clips:[]}:{stories}})
   await page.route('**/api/**',populated)
   await page.goto(base+'?app=1')
   await id('radio-next-6').waitFor()
   await page.waitForFunction(()=>document.querySelector('[data-testid=radio-axis-view]')?.clientHeight===402)
   await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))))
   for(const tag of ['radio-play','radio-next','radio-speed','radio-next-play-0','radio-next-remove-0','bar-play']){
     check(await id(tag).evaluate(el=>{
       const css=getComputedStyle(el)
       return css.backgroundImage==='none'&&css.borderImageSource==='none'&&css.backgroundColor==='rgba(0, 0, 0, 0)'&&!el.hasAttribute('data-rothko')
     }),tag+' shares the containing field without a separate color block')
   }
   await id('radio-loading').waitFor({state:'detached'})
   const priorSize=page.viewportSize()
   for(const width of [320,390,430]){
     await page.setViewportSize({width,height:844})
     await page.waitForFunction(w=>document.querySelector('[data-testid=radio-page]').clientWidth===w,width)
     check(await page.evaluate(()=>{
       const rect=id=>document.querySelector('[data-testid="'+id+'"]').getBoundingClientRect()
       const axis=rect('radio-axis'), first=rect('radio-next-0'), last=rect('radio-next-6'), view=rect('radio-axis-view')
       return getComputedStyle(document.querySelector('[data-testid=radio-next-list]')).overflowY==='visible' && ['radio-axis-prev','radio-axis-next','radio-next-all'].every(id=>{
         const r=rect(id)
         return Math.abs(r.top-axis.top)<1 && r.width>=44 && r.right<=axis.right+1
       }) && first.width>=innerWidth-24 && rect('radio-next-play-0').width>=innerWidth-188 && first.top-view.top>=11 && view.bottom-last.bottom>=11
     }), 'queue header stays on one line and end rows have room to fade at '+width)
     check(await id('radio-page').evaluate(el=>{
       el.scrollLeft=80
       return el.scrollLeft===0 && el.scrollWidth===el.clientWidth && document.documentElement.scrollWidth===innerWidth
     }), 'Radio is vertically scrollable only at '+width)
   }
   await page.setViewportSize(priorSize)
   await page.waitForFunction(()=>[0,1].every(i=>document.querySelector('[data-testid=radio-next-'+i+']')?.hasAttribute('data-rothko')))
   const fields=await Promise.all([0,1].map(i=>id('radio-next-'+i).evaluate(el=>decodeURIComponent(getComputedStyle(el).borderImageSource))))
   check(fields[0]!==fields[1], 'queue stories have distinct paint')
   for(const n of [0,1]){
     check(await id('radio-next-'+n).evaluate(async el=>{
       const css=getComputedStyle(el), pad=parseFloat(css.borderImageOutset)
       const canvas=document.createElement('canvas')
       const side=parseFloat(css.borderImageOutset.split(' ')[1])
       const w=canvas.width=el.offsetWidth+2*side,h=canvas.height=el.offsetHeight+2*pad
       const ctx=canvas.getContext('2d'), img=new Image()
       img.src=css.borderImageSource.slice(5,-2)
       await img.decode()
       ctx.drawImage(img,0,0,w,h)
       const alpha=(x,y)=>ctx.getImageData(x,y,1,1).data[3]
       const center=alpha(w/2,h/2)
       return side>0 && center>0 && alpha(side+6,h/2)>0 && alpha(w-side-6,h/2)>0 && alpha(0,h/2)<center && alpha(w-1,h/2)<center &&
         [pad-2,h-pad+1].every(y=>alpha(w/2,y)>0 && alpha(w/2,y)<255)
     }), 'queue paint feathers at both sides and blends across both neighbors')
   }
   check(await id('radio-next-0').evaluate(first=>{
     const next=document.querySelector('[data-testid=radio-next-1]')
     const a=first.getBoundingClientRect(), b=next.getBoundingClientRect()
     return b.top-a.top===54 && a.bottom+parseFloat(getComputedStyle(first).borderImageOutset)>b.top
   }), 'queue paint overlaps at the compact drag pitch')
   const stage=id('onair-field')
   const rect=await stage.boundingBox()
   const rim=()=>page.screenshot({clip:{x:Math.ceil(rect.x)+14,y:Math.floor(rect.y)-6,width:Math.floor(rect.width)-28,height:6}})
   const painted=await rim()
   const strip=await page.addStyleTag({content:'[data-testid=onair-field]{visibility:hidden!important}'})
   const bare=await rim()
   await strip.evaluate(el=>el.remove())
   check(!painted.equals(bare)&&painted.equals(await rim()),'the shared stage paints a repeatable brush rim beyond its content')
   await page.setViewportSize({width:320,height:844})
   const axisX=()=>id('radio-axis-ornament').evaluate(el=>el.getBoundingClientRect().left)
   // Wait for the narrow ornament before comparing the two tabs across a resize.
   await page.waitForFunction(()=>document.querySelector('[data-testid=radio-axis-ornament]')?.getBoundingClientRect().width===38)
   const before=await axisX()
   await id('radio-next-all').click()
   await page.waitForFunction(()=>document.querySelector('[data-testid=radio-axis-view]').clientHeight===17*54+24)
   await id('radio-next-16').scrollIntoViewIfNeeded()
   check(await id('radio-next-16').evaluate(row=>{
     const view=document.querySelector('[data-testid=radio-axis-view]').getBoundingClientRect()
     return view.bottom-row.getBoundingClientRect().bottom>=11 && row.getBoundingClientRect().right<=innerWidth
   }), 'expanded queue leaves room for the final wash')
   await id('radio-axis-next').click()
   await page.waitForFunction(()=>document.querySelector('[data-testid=radio-axis-next]').getAttribute('aria-pressed')==='true')
   check(Math.abs(await axisX()-before)<1,'Heard keeps the queue ornament still')
   await page.setViewportSize(priorSize)
   check(!errors.length,'populated queue settles without resize errors '+errors.join(', '))
   await page.unroute('**/api/**',populated)
   await page.addInitScript(()=>{Object.defineProperty(navigator,'deviceMemory',{value:4})})
   await page.goto(base+'?app=1')
   await page.waitForFunction(()=>document.querySelectorAll('[data-testid=onair-field] path').length===4)
   check(await page.evaluate(()=>document.documentElement.hasAttribute('data-slow') && getComputedStyle(document.querySelector('[data-testid=onair-bloom]')).transitionDuration==='0s'),'shared slow-host detector disables playing transitions')
   await page.waitForTimeout(550)
   const quiet=await drawing()
   await page.waitForTimeout(240)
   const resting=quiet.length>100 && quiet===await drawing()
   await checkReversal(false)
   await id('bar-mark').click()
   const entry=await id('appearance-menu').evaluate(el=>getComputedStyle(el).transitionDuration)
   console.log('slow Simplex',resting,entry)
   check(resting && entry==='0.16s','slow hosts keep the mark still and fade the tray')
   await page.waitForTimeout(220)
   await observeExit()
   await page.keyboard.press('Escape')
   await page.waitForFunction(()=>document.activeElement?.dataset.testid==='bar-mark')
   check(await page.locator('[data-exact-leaving]').count()===0,'slow dismissal leaves no renderer copy')
   await id('appearance-menu').waitFor({state:'hidden'})
   await checkExit()
   const coats=await id('onair-field').locator('path').evaluateAll(nodes=>nodes.map(el=>{
     const fill=getComputedStyle(el).fill
     const m=fill.match(/^rgba\([^,]+,[^,]+,[^,]+,\s*([^)]+)\)$/)
     return [m?Number(m[1]):1,fill]
   }))
   check(coats.map(c=>+c[0]).every((v,i)=>Math.abs(v-[0.172,0.2692,0.8265736,1][i])<0.005) && coats[3][1]==='rgb(86, 13, 19)' && await id('field-strokes').count()===0,'tier one keeps a solid Rothko body without washes')
 }
 check(!errors.length,'scoped assets, focus and page errors '+errors.join(', '))
} finally {await browser.close()}
