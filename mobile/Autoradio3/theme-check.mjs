// Failures: delayed menu, static swatches, lost choices, OS scheme ignored,
// root-relative modules, and a deep link escaping the preview.
import fs from 'node:fs'
import path from 'node:path'
const pnpm = path.join(process.env.FRONTEND, 'node_modules/.pnpm')
const { chromium } = await import(path.join(pnpm,fs.readdirSync(pnpm).find(n=>n.startsWith('playwright@')),'node_modules/playwright/index.mjs'))
const browser = await chromium.launch()
const root = process.env.STATIC_WEB
const base = process.env.BASE || 'https://choir.news/exact3/'
try {
 const page = await browser.newPage({viewport:{width:390,height:844},colorScheme:'light'})
 page.setDefaultTimeout(3500)
 const id = name => page.getByTestId(name)
 const check = (yes,msg) => { if(!yes) throw Error(msg); console.log('ok',msg) }
 const errors=[]
 page.on('pageerror',e=>errors.push(e.message.slice(0,100)))
 page.on('request',r=>{if(/^\/(assets\/|exact-(app-)?modules[./])/.test(new URL(r.url()).pathname)) errors.push('escaped asset')})
 page.on('response',r=>{if(new URL(r.url()).pathname.startsWith('/exact3/') && r.status()>=400)errors.push('missing preview resource')})
 if(root) await page.route('**/*',r=>{
   const p=new URL(r.request().url()).pathname
   if(p.startsWith('/api/'))return r.fulfill({json:p.includes('resolve')?{route:{bare:'/pub/test',permalink:'/pub/test/v1'},title:'Test',artifact:{render_model:[]}}:p.includes('clips')?{clips:[]}:{stories:[]}})
   if(!p.startsWith('/exact3/')) return r.abort()
   const file=path.resolve(root,p.slice(8)||'index.html')
   return file.startsWith(root+'/') && fs.existsSync(file) && fs.statSync(file).isFile()?r.fulfill({path:file}):r.fulfill({path:path.join(root,'shell.html')})
 })
 await page.goto(base)
 await id('bar-mark').waitFor()
 const brushes=()=>page.waitForFunction(()=>[...document.images].filter(i=>i.src.includes('/exact3/assets/brush/') && i.naturalWidth>0).length>=3)
 await brushes()
 const timings=[]
 for(let n=0;n<5;n++){
   await id('bar-mark').evaluate(el=>el.addEventListener('click',()=>window.markAt=performance.now(),{once:true,capture:true}))
   await id('bar-mark').click()
   await id('appearance-menu').waitFor()
   timings.push(await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve(Math.round(performance.now()-window.markAt)))))))
   await page.waitForFunction(()=>document.activeElement?.dataset.testid==='menu-close')
   await id('menu-close').click()
 }
 console.log('click to two frames ms',timings)
 check(timings.sort((a,b)=>a-b)[2]<200,'Simplex median below 200ms')
 await id('bar-mark').click()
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
   const family=doc.type.read.split(',')[0]
   const heading=root?'radio-no-overlap':'radio-onair-title'
   if(name!=='default') check(await id('theme-'+name).evaluate((el,f)=>[...el.querySelectorAll('*')].some(n=>n.childElementCount===0 && n.textContent.trim() && getComputedStyle(n).fontFamily.startsWith(f) && parseFloat(getComputedStyle(n).fontSize)===17),family),name+' card reading family')
   check(await id(heading).evaluate((el,f)=>getComputedStyle(el).fontFamily.startsWith(f),family),name+' selected reading family')
   check(await id('theme-'+name).getAttribute('aria-pressed')==='true',name+' selected in both modes')
 }
 await id('mode-system').click()
 const light=await paper()
 await page.emulateMedia({colorScheme:'dark'})
 await page.waitForFunction(c=>getComputedStyle(document.querySelector('[data-testid=theme-root]')).backgroundColor!==c,light)
 const dark=await paper()
 await page.reload()
 await id('bar-mark').waitFor()
 check(await paper()===dark && (await id('theme-name').innerText()).includes('Newsprint'),'OS scheme and persisted choice')
 check(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'mobile width')
 check(await page.locator('img[src*="/assets/brush/"]').count()===0,'Newsprint omits painted layers')
 await id('bar-mark').click()
 await id('theme-rothko').click()
 await id('menu-close').click()
 await brushes()
 await page.reload()
 await brushes()
 check(await id('theme-name').innerText().then(name=>name.includes('Rothko')),'Rothko brushes return after Newsprint and reload')
 if(!root) {
   // A public revision can change mid-check. Compare the stable route.
   page.setDefaultTimeout(20000)
   await id('radio-onair-cta').click()
   await id('reader-title').waitFor()
   const address=new URL(page.url())
   check(address.pathname==='/exact3/read' && !!address.searchParams.get('page'),'public story address')
   await page.reload()
   await id('reader-title').waitFor()
   check(page.url()===address.href,'same public story after reload')
   await id('reader-close').click()
   await id('radio-onair-cta').waitFor()
   check(new URL(page.url()).pathname==='/exact3/','back to public radio')
 }
 check(!errors.length,'scoped assets, focus and page errors '+errors.join(', '))
} finally {await browser.close()}
