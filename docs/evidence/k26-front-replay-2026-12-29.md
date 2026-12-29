# Exact 3 global front replay

Offline control using the [scripted pair](k27-front-pair.json) at
1e954005ef and the unchanged 60eda84ab5 Web package. Before checking,
require both orders to match, reject a changed article after the resolver
advances, open the corrected lead on a fresh B load and recover the old
body by direct permalink.

Chromium and WebKit at 390 × 844 both matched all four bare routes and
titles in each edition in document order. The score identifies the
rendered body independently of the resolver log. The publication is
`pub-sports-fe20fcd64a746ce7`. Its scripted version IDs append -v1 or -v2.

| Action | Expected | Observed in both engines |
| --- | --- | --- |
| Display edition-2, advance resolver to edition-3, press second row | v1, 112-108 | **Mismatch**, bare route opened v2, 112-110 |
| Load edition-3 and press lead | v2, 112-110 | Bare route opened v2, 112-110 |
| Open edition-2 story permalink directly | v1, 112-108 | /v1 opened v1, 112-108 |

The UI identifies a row by bare route. The replay observes the displayed
title and route, with the expected revision supplied by the fixture. No
front identity is inferred from the witness digest. This tests a fresh
load of B and a direct story pin. Cold replay of A, revocation, private
order and mobile hosts remain open. See the [client trace](../definitions/choir-exact-mobile-and-release-2026-12-27.ledger.md).

Save the block as /tmp/k125pair.mjs. From the repository root with
frontend Playwright installed, run `node /tmp/k125pair.mjs /path/to/packaged/web`.
The control exits 1 on the observed mismatch. All requests are intercepted.
The resolver maps revision_id to version.id and body to artifact.content.
Times and placeholder hashes outside the comparison are fixture metadata.

```js
import fs from 'node:fs'
import path from 'node:path'
import assert from 'node:assert/strict'
const pnpm=path.resolve('frontend/node_modules/.pnpm')
const {chromium,webkit}=await import(path.join(pnpm,fs.readdirSync(pnpm).find(n=>n.startsWith('playwright@')),'node_modules/playwright/index.mjs'))
const [A,B]=JSON.parse(fs.readFileSync('docs/evidence/k27-front-pair.json')).editions
const root=fs.realpathSync(process.argv[2])
const base='https://choir.news/exact3/'
const a=A.stories[1],b=B.stories[0]
assert.equal(a.route.bare,b.route.bare)
assert.notEqual(a.revision_id,b.revision_id)
for(const engine of [chromium,webkit]){
 const browser=await engine.launch()
 try{
  const page=await browser.newPage({viewport:{width:390,height:844},serviceWorkers:'block'})
  page.setDefaultTimeout(5000)
  const id=k=>page.getByTestId(k)
  let current=A
  const reads=[]
  await page.route('**/*',r=>{
   const u=new URL(r.request().url())
   if(u.href.startsWith(base)){
    const f=path.resolve(root,u.pathname.slice(8)||'index.html')
    return r.fulfill({path:f.startsWith(root+'/')&&fs.existsSync(f)&&fs.statSync(f).isFile()?f:path.join(root,'shell.html')})
   }
   if(u.pathname==='/api/platform/publications/resolve'){
    const route=u.searchParams.get('route')
    const s=current.stories.find(x=>x.route.bare===route)??[a,b].find(x=>x.route.permalink===route)
    assert.equal(s.part,'body')
    reads.push([route,s.revision_id])
    return r.fulfill({json:{route:{...s.route,path:s.route.bare,state:'active'},
     publication:{kind:'story',state:'published',id:s.publication_id,title:s.title,slug:s.route.bare.split('/').pop()},
     version:{id:s.revision_id,revision:s.latest_revision,content_hash:s.content_digest,source_revision_hash:'fixture',projection_hash:'fixture',manifest_hash:'fixture',published_at:current.clock},
     artifact:{body_doc:{schema:'choir.texture_doc.v1'},manifest_id:'fixture',media_type:'text/plain',render_model:[],content:s.body},references:[],citations:[]}})
   }
   if(u.pathname==='/api/platform/publications/front')return r.fulfill({json:{stories:current.stories.map(s=>({...s,dek:''}))}})
   return r.fulfill({json:u.pathname==='/auth/session'?{authenticated:false}:{clips:[],stories:[]}})
  })
  async function show(){
   await page.goto(base+'paper')
   await id('paper-read-3').waitFor()
   assert.deepEqual(await page.locator('[data-testid^=paper-read-]').evaluateAll(es=>es.map(e=>[e.id,e.getAttribute('aria-label')])),current.stories.map(s=>['front-'+s.route.bare,'Read '+s.title]))
   console.log(engine.name(),current.id,'order matches')
  }
  async function observe(expected){
   await id('reader-page').getByText(/112-10[8]|112-110/).first().waitFor()
   const text=await id('reader-page').innerText()
   const actual=[a,b].find(s=>text.includes(s.body))
   assert.equal(actual.revision_id,reads.at(-1)[1])
   console.log('wanted',expected.revision_id,'received',...reads.at(-1))
   return actual.revision_id===expected.revision_id
  }
  await show()
  current=B
  await id('paper-read-1').click()
  const preserved=await observe(a)
  await show()
  await id('paper-read-0').click()
  assert.ok(await observe(b))
  await page.goto(base+'read?page='+encodeURIComponent(a.route.permalink))
  assert.ok(await observe(a))
  if(!preserved)process.exitCode=1
 }finally{await browser.close()}
}
```
