// Fail if either app lacks the first story, the scroll target, or the menu.
// Run from the repo root. E2 and E3 are the two static web build directories.
import fs from 'node:fs'
import path from 'node:path'
import assert from 'node:assert/strict'
import {gzipSync} from 'node:zlib'
const pnpm=path.resolve(process.env.FRONTEND||'frontend','node_modules/.pnpm')
const {chromium,webkit}=await import(path.join(pnpm,fs.readdirSync(pnpm).find(n=>n.startsWith('playwright@')),'node_modules/playwright/index.mjs'))
assert(process.argv.length>2,'Supply an ordered list, e.g. 2 3 3 2 3:100')
const browser=await (process.env.WK?webkit:chromium).launch()
const stories=Array.from({length:100},(_,i)=>{
 const bare='/pub/texture/harbour-'+i
 return {title:'Harbour report '+i+' on new ferry routes and ticket prices',dek:'The city council approved a second crossing after the bridge repairs. The new service will start on Monday.',latest_revision:2,publication_id:'pub-'+i,kind:'story',section:'transport',sections:['transport'],route:{bare,permalink:bare+'/v2'},updated_at:'2026-12-29T12:00:00Z',published_at:'2026-12-29T12:00:00Z',version_count:2,source_count:4}
})
async function trial(v,n){
 const three=v!=='2',root=path.resolve(process.env[three?'E3':'E2']),prefix=three?'/exact3/':'/exact/'
 const url='https://choir.news'+prefix+(three?'paper':'p/paper')
 const page=await browser.newPage({viewport:{width:390,height:844},reducedMotion:process.env.CALM?'reduce':'no-preference',colorScheme:'light',serviceWorkers:'block'})
 page.setDefaultTimeout(20000)
 const urls=[],errors=[],files=new Map()
 page.on('pageerror',e=>errors.push(e.message.slice(0,140)))
 await page.route('**/*',r=>{
  const u=new URL(r.request().url()),p=u.pathname
  urls.push(p)
  if(p.startsWith(prefix)){
   let f=path.resolve(root,p.slice(prefix.length)||'index.html')
   if(p===new URL(url).pathname&&three)f=path.join(root,"paper","index.html")
   if(!three&&p===new URL(url).pathname)f=path.join(root,'index.html')
   if(!f.startsWith(root+'/')||!fs.existsSync(f)||!fs.statSync(f).isFile()){
    errors.push('Missing asset '+p)
    return r.abort()
   }
   files.set(f,fs.statSync(f).size)
   return r.fulfill({path:f})
  }
  if(p.endsWith('/publications/front'))return r.fulfill({json:{stories:stories.slice(0,n),sections:[{id:'transport',label:'Transport'}]}})
  if(p.endsWith('/podcast-clips'))return r.fulfill({json:{clips:[],generated_at:'2026-12-29T12:00:00Z'}})
  return r.fulfill({json:p==='/auth/session'?{authenticated:false}:{}})
 })
 const c=process.env.WK?null:await page.context().newCDPSession(page)
 const prof=process.env.PROFILE
 if(prof)assert(c,'PROFILE requires Chromium')
 const mark=async name=>{if(prof)await page.evaluate(n=>console.timeStamp(n),name)}
 const metrics=async()=>Object.fromEntries(((await c?.send('Performance.getMetrics'))?.metrics||[]).map(m=>[m.name,m.value]))
 const delta=(a,b)=>Object.fromEntries(['TaskDuration','ScriptDuration','LayoutDuration','RecalcStyleDuration'].filter(k=>k in b).map(k=>[k,Math.round(1000*(b[k]-a[k]))]))
 await c?.send('Performance.enable')
 if(prof){
  await c.send('Profiler.enable')
  await c.send('Profiler.start')
  await c.send('Tracing.start',{categories:'devtools.timeline',transferMode:'ReportEvents'})
 }
 const trace=[]
 c?.on('Tracing.dataCollected',e=>trace.push(...e.value))
 await page.addInitScript(({three,v})=>{
  window.longs=[]
  if(PerformanceObserver.supportedEntryTypes.includes('longtask'))new PerformanceObserver(l=>longs.push(...l.getEntries().map(e=>e.duration))).observe({type:'longtask'})
  if(v==='hide'||v==='skip'){
   const s=document.createElement('style')
   s.textContent=v==='hide'?'[data-testid^=paper-field-]{display:none!important}':'[data-testid^=paper-story-]{content-visibility:auto;contain-intrinsic-size:auto 200px}'
   document.addEventListener('DOMContentLoaded',()=>document.head.append(s))
  }
  function first(){
   const el=document.querySelector(three?'[data-testid=paper-read-0]':'[data-testid="paper-story-/pub/texture/harbour-0"]')
   if(el?.textContent.includes('Harbour report 0')&&el.getBoundingClientRect().height>0)requestAnimationFrame(()=>window.ready127=performance.now())
   else requestAnimationFrame(first)
  }
  requestAnimationFrame(first)
 },{three,v})
 await mark('boot')
 const a=await metrics()
 await page.goto(url,{waitUntil:'domcontentloaded'})
 await page.waitForFunction(()=>window.ready127)
 await page.waitForTimeout(800)
 const b=await metrics()
 const data=await page.evaluate(three=>({
  ready:Math.round(window.ready127),long:Math.round(Math.max(0,...longs)),
  rows:document.querySelectorAll(three?'[data-testid^=paper-read-]':'[data-testid^="paper-story-/pub/"]').length,
  dom:document.getElementsByTagName('*').length,paths:document.getElementsByTagName('path').length
 }),three)
 assert(data.rows>0 && (!three||data.rows===n))
 await c?.send('HeapProfiler.collectGarbage')
 if(c)data.heap=+((await c.send('Runtime.getHeapUsage')).usedSize/1e6).toFixed(1)
 await mark('idle')
 const d=await metrics()
 await page.waitForTimeout(prof?3000:1000)
 await mark('scroll')
 const e=await metrics()
 const scroll=await page.evaluate(async three=>{
  const el=document.querySelector(three?'[data-testid=paper-page]':'[data-testid=paper-scroll]')
  const frame=()=>new Promise(resolve=>requestAnimationFrame(()=>resolve(performance.now())))
  const gaps=[]
  let last=await frame()
  for(let i=1;i<=48;i++){
   el.scrollTop=24*i
   let now=await frame()
   gaps.push(now-last)
   last=now
  }
  gaps.sort((a,b)=>a-b)
  return {top:el.scrollTop,p95:Math.round(gaps[45]),slow:gaps.filter(g=>g>33.4).length,wall:Math.round(gaps.reduce((a,b)=>a+b,0))}
 },three)
 assert.equal(scroll.top,1152)
 const f=await metrics()
 await page.waitForTimeout(350)
 await mark('menu')
 const g=await metrics()
 const menu=await page.evaluate(async three=>{
  const start=performance.now()
  document.querySelector('[data-testid=bar-mark]').click()
  const frame=()=>new Promise(resolve=>requestAnimationFrame(resolve))
  for(let i=0;i<100;i++){
   await frame()
   if(document.querySelector(three?'[data-testid=menu-settings]':'[data-testid=place-settings]')?.getBoundingClientRect().height){
    await frame()
    return Math.round(performance.now()-start)
   }
  }
 },three)
 assert(menu)
 assert(urls.some(p=>p.endsWith('/publications/front')))
 await page.waitForTimeout(500)
 const h=await metrics()
 if(prof){
  const done=new Promise(resolve=>c.once('Tracing.tracingComplete',resolve))
  await c.send('Tracing.end')
  await done
  const {profile}=await c.send('Profiler.stop')
  fs.writeFileSync(path.join(prof,v+'.cpuprofile'),JSON.stringify(profile))
  fs.writeFileSync(path.join(prof,v+'.json'),JSON.stringify({traceEvents:trace}))
 }
 assert.deepEqual(errors,[])
 await page.close()
 console.log(JSON.stringify({engine:browser.browserType().name(),version:browser.version(),v,n,calm:!!process.env.CALM,...data,boot:delta(a,b),idle:delta(d,e),scroll:{...scroll,...delta(e,f)},menu,open:delta(g,h),front:urls.filter(p=>p.endsWith('/publications/front')).length,files:files.size,bytes:[...files.values()].reduce((a,b)=>a+b,0),gzip:[...files.keys()].reduce((a,f)=>a+gzipSync(fs.readFileSync(f)).length,0)}))
}
try{
 for(const arg of process.argv.slice(2)){
  const [v,n='60']=arg.split(':')
  assert(['2','3','hide','skip'].includes(v))
  await trial(v,+n)
 }
}finally{await browser.close()}
