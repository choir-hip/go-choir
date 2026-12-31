// Failure cases: a correction overtakes an open front, a withdrawn pin falls
// back to latest, or a stale resolver substitutes B when asked for A.
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'

export async function frontCheck(browser,base,intercept){
  const [A,B]=JSON.parse(readFileSync(new URL('../../docs/evidence/k27-front-pair.json',import.meta.url))).editions
  const lead=A.stories[0], a=A.stories[1], b=B.stories[0]
  assert.equal(a.route.bare,b.route.bare)
  assert.notEqual(a.revision_id,b.revision_id)
  const page=await browser.newPage({viewport:{width:390,height:844},serviceWorkers:'block'})
  page.setDefaultTimeout(6000)
  const id=k=>page.getByTestId(k)
  const reads=[],fronts=[]
  let current=A, mode='normal'
  try{
    await page.route('**/*',intercept)
    await page.route('**/api/platform/publications/front**',r=>{
      fronts.push(r.request().method())
      return r.fulfill({json:{stories:current.stories.map(s=>({...s,dek:''}))}})
    })
    await page.route('**/api/platform/retrieval/search?*',r=>r.fulfill({json:{results:[
      {title:b.title,route_path:b.route.bare,publication_version_id:b.revision_id,snippet:'Archive only text'}
    ]}}))
    await page.route('**/api/platform/publications/resolve**',r=>{
      const route=new URL(r.request().url()).searchParams.get('route')
      reads.push(route)
      if(mode==='withdrawn')return r.fulfill({status:404,json:{}})
      const s=mode==='substitute'?b:current.stories.find(x=>x.route.bare===route)??[lead,a,b].find(x=>x.route.permalink===route)
      if(!s)return r.abort()
      return r.fulfill({json:{route:{...s.route,permalink:mode==='inconsistent'?a.route.permalink:s.route.permalink,path:s.route.bare,state:'active'},
        publication:{kind:'story',state:'published',id:s.publication_id,title:s.title,slug:s.route.bare.split('/').pop()},
        version:{id:s.revision_id,revision:s.latest_revision,content_hash:s.content_digest,source_revision_hash:'fixture',projection_hash:'fixture',manifest_hash:'fixture',published_at:s===a?A.clock:B.clock},
        artifact:{body_doc:{schema:'choir.texture_doc.v1'},manifest_id:'fixture',media_type:'text/plain',render_model:[],content:s.body},references:[],citations:[]}})
    })
    async function show(edition){
      current=edition
      await page.goto(base+'paper')
      await id('paper-read-3').waitFor()
      assert.deepEqual(await page.locator('[data-testid^=paper-read-]').evaluateAll(es=>es.map(e=>[e.id,e.getAttribute('aria-label')])),
        edition.stories.map(s=>['front-'+s.route.bare,'Read '+s.title]))
    }
    async function opened(s){
      await id('reader-title').waitFor()
      assert.equal(reads.at(-1),s.route.permalink)
      const u=new URL(page.url())
      const route=u.pathname.startsWith('/pub/texture/')?decodeURIComponent(u.pathname):u.searchParams.get('page')
      assert.equal(route,s.route.permalink)
      assert.equal(await id('reader-title').innerText(),s.title)
      assert.equal(s.part,'body')
      assert.ok((await id('reader-page').innerText()).includes(s.body))
    }
    // Paper can appear a full network round trip before the radio queue.
    // Sample the first painted rows, then keep the clip request blocked.
    let release
    const gate=new Promise(resolve=>{release=resolve})
    const clipsPattern='**/api/platform/podcast-clips**'
    const delayClips=async r=>{
      await gate
      await r.fulfill({json:{clips:[]}})
    }
    await page.route(clipsPattern,delayClips)
    await page.addInitScript(()=>{
      if(!location.pathname.endsWith('/paper')||sessionStorage.firstSample)return
      sessionStorage.firstSample='1'
      function sample(){
        const rows=[...document.querySelectorAll('[data-testid^="paper-story-"]')]
        if(rows.length<4||!rows[0].offsetHeight)return requestAnimationFrame(sample)
        window.firstPaper={bar:document.querySelector('[data-testid=bar-now]').getBoundingClientRect().top,
          tops:rows.map(e=>e.getBoundingClientRect().top),
          painted:rows.every(e=>e.querySelector('[data-testid=field-contour] [data-testid=coat-body]')?.getBoundingClientRect().width>=e.offsetWidth-10)}
      }
      requestAnimationFrame(sample)
    })
    try{
      await show(A)
      await page.waitForFunction(()=>window.firstPaper)
      assert.equal(await id('paper-read-0').isEnabled(),true)
      assert.equal(await id('paper-play-1').count(),0)
    }finally{release();await page.unroute(clipsPattern,delayClips)}
    await id('paper-queue-0').waitFor()
    await id('paper-play-1').waitFor()
    const geometry=await page.evaluate(()=>({...window.firstPaper,
      barReady:document.querySelector('[data-testid=bar-now]').getBoundingClientRect().top,
      ready:[...document.querySelectorAll('[data-testid^="paper-story-"]')].map(e=>e.getBoundingClientRect().top)}))
    assert.deepEqual(geometry.ready,geometry.tops,'audio readiness moved the Paper rows')
    assert.equal(geometry.barReady,geometry.bar,'audio readiness moved the bottom bar')
    assert.ok(geometry.painted,'first Paper rows need painted contours')
    current=B
    await id('paper-read-0').click()
    await opened(lead)
    await page.goBack()
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='paper-read-0')
    for(const recent of [false,true]){
      await id('bar-mark').click()
      await id('launcher-search').fill('112-108')
      const hit=id('launcher-hit').filter({hasText:a.title})
      if(recent)await hit.filter({hasText:'Recent'}).waitFor()
      await hit.click()
      await opened(a)
      await page.goBack()
      await page.waitForFunction(()=>document.activeElement?.dataset.testid==='paper-read-1')
    }
    await id('bar-mark').click()
    await id('launcher-search').fill('Archive only text')
    const archive=id('launcher-hit')
    await archive.waitFor()
    assert.ok((await archive.innerText()).includes(a.title))
    assert.ok((await archive.innerText()).includes('In this edition · v1'))
    await archive.click()
    await opened(a)
    await page.goBack()
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='paper-read-1')
    await id('paper-read-1').click()
    await opened(a)
    await page.goBack()
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='paper-read-1')
    // Private selection moves the same correction target to the first
    // row. It must still point to A and leave the global order alone.
    await id('paper-mine').click()
    await id('paper-choose-topics').click()
    await id('topic-text').fill('112-108')
    await id('topic-add').click()
    await id('topics-done').click()
    await id('paper-read-0').filter({hasText:a.title}).waitFor()
    assert.equal(await id('paper-read-1').count(),0)
    await id('paper-read-0').click()
    await opened(a)
    await page.goBack()
    await id('section-front').click()
    await id('paper-read-1').filter({hasText:a.title}).waitFor()
    assert.deepEqual(fronts,['GET'])
    await show(B)
    await id('paper-read-0').click()
    await opened(b)
    await page.goto(base+'read?page='+encodeURIComponent(a.route.permalink))
    await opened(a)
    for(mode of ['substitute','withdrawn']){
      await show(A)
      current=B
      await id('paper-read-1').click()
      await id('reader-failed').waitFor()
      assert.equal(await id('reader-title').count()+await id('reader-menu').count()+await id('reader-versions').count(),0)
    }
    mode='inconsistent'
    await page.goto(base+'read?page='+encodeURIComponent(b.route.bare))
    await id('reader-title').waitFor()
    await id('reader-page').getByText(b.body,{exact:true}).waitFor()
    assert.equal(await id('reader-menu').count()+await id('reader-versions').count()+await id('reader-share-sheet').count(),0)
    assert.deepEqual(reads,[...[lead,a,a,a,a,a,b,a,a,a].map(s=>s.route.permalink),b.route.bare])
    await show({...A,stories:A.stories.map(s=>s===a?{...a,route:b.route}:s)})
    assert.ok(await id('paper-read-1').isDisabled())
    mode='normal'
    let resume
    const hold=new Promise(resolve=>{resume=resolve})
    const waitForClips=async r=>{await hold;await r.fulfill({json:{clips:[]}})}
    await page.route(clipsPattern,waitForClips)
    const barTop=()=>id('bar-now').evaluate(el=>el.getBoundingClientRect().top)
    try{
      await page.goto(base+'?app=1')
      await id('launch-field').getByTestId('coat-body').first().waitFor()
      assert.deepEqual(await id('launch-field').boundingBox(),await id('radio-loading').boundingBox())
      assert.equal(await id('launch-field').locator('[data-testid=field-strokes] svg').count(),3)
      await show(A)
      const top=await barTop()
      await id('paper-read-0').click()
      await opened(lead)
      assert.equal(await barTop(),top,'opening Reader moved the pending bar')
      resume()
      await id('bar-title').waitFor()
      assert.equal(await barTop(),top,'audio moved the Reader bar')
    }finally{resume();await page.unroute(clipsPattern,waitForClips)}
    console.log('ok Paper preserves the displayed correction target and refuses substitution or withdrawal')
  }finally{await page.close()}
}
