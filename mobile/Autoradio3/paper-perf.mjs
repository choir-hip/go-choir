// FRONTEND=/path/to/frontend node paper-perf.mjs BASE_PACKAGE CANDIDATE_PACKAGE
// Count Exact Web turns after releasing a held feed. Timing is diagnostic.
import fs from 'node:fs'
import path from 'node:path'
import assert from 'node:assert/strict'
const pnpm = path.join(process.env.FRONTEND, 'node_modules/.pnpm')
const {chromium} = await import(path.join(pnpm,fs.readdirSync(pnpm).find(n=>n.startsWith('playwright@')),'node_modules/playwright/index.mjs'))
const roots = process.argv.slice(2).map(dir=>path.resolve(dir))
assert.equal(roots.length,2)
const stories = Array.from({length:60},(_,i)=>({
  title:'Harbour report '+i,dek:'An update from the harbour.',latest_revision:1,
  route:{bare:'/pub/texture/t'+i,permalink:'/pub/texture/t'+i+'/v1'}
}))
const browser = await chromium.launch()
try {
  for(const index of [0,1,1,0,0,1,1,0,0,1]){
    const root = roots[index]
    const html = fs.readFileSync(path.join(root,'paper/index.html'),'utf8')
    const marker = 'function turn(body){'
    assert.equal(html.split(marker).length,2,'Exact turn instrumentation changed')
    const page = await browser.newPage({viewport:{width:390,height:844},reducedMotion:'reduce',serviceWorkers:'block'})
    const errors = []
    page.on('pageerror',e=>errors.push(e.message))
    let release
    const held = new Promise(resolve=>{ release=resolve })
    await page.route('**/*',async route=>{
      const p = new URL(route.request().url()).pathname
      if(p==='/exact3/paper') return route.fulfill({contentType:'text/html',body:html.replace(marker,marker+'window.turns=(window.turns||0)+1;')})
      if(p==='/auth/session') return route.fulfill({json:{authenticated:false}})
      if(p==='/api/platform/publications/front'){
        await held
        return route.fulfill({json:{stories}})
      }
      if(p.startsWith('/api/')) return route.fulfill({json:p.includes('clips')?{clips:[]}:{stories:[]}})
      const file = path.resolve(root,p.slice('/exact3/'.length))
      if(p.startsWith('/exact3/') && file.startsWith(root+'/') && fs.statSync(file,{throwIfNoEntry:false})?.isFile()) return route.fulfill({path:file})
      return route.abort()
    })
    await page.goto('https://choir.news/exact3/paper')
    await page.waitForTimeout(500)
    await page.evaluate(()=>{
      window.turns=0
      const start=performance.now()
      requestAnimationFrame(function check(){
        if(document.querySelector('[data-testid=paper-play-1]')) window.readyMs=performance.now()-start
        else requestAnimationFrame(check)
      })
    })
    release()
    await page.waitForFunction(()=>window.readyMs>0,null,{timeout:5000})
    await page.waitForTimeout(200)
    assert.deepEqual(errors,[])
    console.log(index?'candidate':'baseline',await page.evaluate(()=>({turns:window.turns,ms:Math.round(window.readyMs)})))
    await page.close()
  }
} finally { await browser.close() }
