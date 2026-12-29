// Failure cases: background presses leak, dragging moves both windows, resize
// loses geometry on reload, narrowing loses focus, last close strands the user.
import assert from 'node:assert/strict'
export async function desktopCheck(page, base) {
  const id = name => page.getByTestId(name)
  const box = async name => {
    const rect = await id('frame-'+name).boundingBox()
    assert.ok(rect)
    return rect
  }
  async function drag(control,dx,dy) {
    const r=await id(control).boundingBox()
    const x=r.x+r.width/2,y=r.y+r.height/2
    await page.mouse.move(x,y)
    await page.mouse.down()
    await page.mouse.move(x+dx,y+dy,{steps:8})
    await page.mouse.up()
    await page.waitForTimeout(150)
  }
  await page.setViewportSize({width:1440,height:900})
  await page.goto(base+'paper?section=science')
  await id('move-paper').waitFor()
  const home=await box('home'), paper=await box('paper')
  assert.ok(home.x+home.width<=paper.x)
  await id('zoom-paper').click()
  assert.ok((await box('paper')).width>paper.width)
  await id('zoom-paper').click()
  assert.deepEqual(await box('paper'),paper)
  await drag('east-paper',-50,0)
  const narrow=await box('paper')
  assert.ok(narrow.width<paper.width && narrow.height===paper.height)
  await drag('south-paper',0,-40)
  assert.ok((await box('paper')).height<narrow.height && (await box('paper')).width===narrow.width)
  await id('minimize-paper').click()
  await id('size-home').waitFor()
  assert.equal(await id('frame-paper').evaluate(el=>el.inert),true)
  await id('bar-mark').click()
  await id('minimized-paper').waitFor()
  await id('launcher-dock').getByRole('button',{name:'Autopaper',exact:true}).click()
  await id('size-paper').waitFor()
  assert.equal(new URL(page.url()).searchParams.get('section'),'science')
  await id('paper-radio').click()
  await id('size-home').waitFor()
  await id('raise-paper').waitFor()
  await id('bar-mark').click()
  await id('menu-paper').click()
  await id('size-paper').waitFor()
  assert.equal(new URL(page.url()).searchParams.get('section'),'science')
  await id('paper-radio').click()
  await id('close-home').click()
  await id('paper-radio').click()
  await id('size-home').waitFor()
  assert.equal(new URL(page.url()).searchParams.get('section'),'science')
  await drag('lift-paper',-24,10)
  await id('size-paper').waitFor()
  assert.ok((await box('paper')).x<narrow.x)
  await id('zoom-paper').click()
  await drag('move-paper',-60,40)
  await id('size-paper').waitFor()
  const moved=await box('paper')
  assert.ok(moved.x<paper.x && moved.y>paper.y)
  await drag('size-paper',-70,-60)
  const sized=await box('paper')
  assert.ok(sized.width<moved.width && sized.height<moved.height)
  assert.deepEqual(await box('home'),home)
  await page.reload()
  await id('move-paper').waitFor()
  assert.deepEqual(await box('paper'),sized)
  assert.equal(await page.getByRole('button',{name:'Adjust',exact:true}).count(),0)
  assert.equal(await page.locator('[data-testid^="adjust-"]').count(),0)
  await page.waitForFunction(()=>getComputedStyle(document.querySelector('[data-testid=frame-paper]')).borderImageSource!=='none')
  assert.ok(await id('close-home').evaluate(el=>!!el.closest('[inert]')))
  const closeHome=await id('close-home').boundingBox()
  await id('raise-home').click({position:{x:8,y:8}})
  await page.waitForFunction(()=>document.activeElement?.closest('[data-testid=frame-home]'))
  assert.ok(closeHome)
  await id('raise-paper').waitFor()
  assert.equal(await id('radio-page').evaluate(el=>!!el.closest('[inert]')),false)
  await page.setViewportSize({width:839,height:900})
  await id('move-home').waitFor({state:'hidden'})
  assert.equal(await id('radio-page').isVisible(),true)
  await page.setViewportSize({width:1440,height:900})
  await id('move-home').waitFor()
  assert.deepEqual(await box('paper'),sized)
  const grip=await id('size-home').boundingBox()
  await page.mouse.move(grip.x+10,grip.y+10)
  await page.mouse.down()
  await page.mouse.move(grip.x-90,grip.y-90,{steps:6})
  await page.setViewportSize({width:839,height:900})
  await id('size-home').waitFor({state:'hidden'})
  await page.mouse.up()
  await page.setViewportSize({width:1440,height:900})
  await id('size-home').waitFor()
  assert.deepEqual(await box('home'),home)
  await id('close-home').click()
  await id('close-paper').click()
  await id('bar-mark').click()
  await id('menu-radio').click()
  await id('move-home').waitFor()
  console.log('ok desktop move, resize, focus, restoration, last close and reopen')
}

// A requested revision must never show a different response. Keeping an
// article open must retain the rendered body and scroll across focus changes.
export async function revisionCheck(page,base){
  const id=name=>page.getByTestId(name)
  const bare='/pub/texture/compare'
  const match='**/api/platform/publications/resolve**'
  const resolve=r=>{
    const route=new URL(r.request().url()).searchParams.get('route')
    const revision=route===bare+'/v2'?2:4
    return r.fulfill({json:{
      ...(revision===4?{image_url:'https://choir.news/test-art.png',image_alt:'Lock',image_provenance:{creator:'Harbour',license:'CC BY'}}:{}),
      route:{path:bare,state:'active',bare,permalink:bare+'/v'+revision},publication:{kind:'story',state:'published',id:'edition',title:'Edition '+revision,slug:'compare'},
      version:{revision,id:'ver-'+revision,content_hash:'a',source_revision_hash:'b',projection_hash:'c',manifest_hash:'d',published_at:'2026-12-27T20:00:00Z'},nav:{revision,prev:revision===4?2:0},
      citations:[],artifact:{body_doc:{schema:'choir.texture_doc.v1'},manifest_id:'test',media_type:'text/plain',render_model:[],content:('Revision '+revision+' content. ').repeat(300)},references:[]
    }})
  }
    await page.route('**/test-art.png',r=>r.fulfill({contentType:'image/png',body:Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=','base64')}))
  await page.route(match,resolve)
  try{
    for(const address of [bare.slice(1)+'/v2','?page='+encodeURIComponent(bare+'/v2'),'#'+bare+'/v2']){
      await page.goto(base+address)
      await id('reader-title').filter({hasText:'Edition 2'}).waitFor()
      assert.equal(await id('reader-art').count(),0)
      await page.reload()
      await id('reader-title').filter({hasText:'Edition 2'}).waitFor()
      await page.goto(base+'paper')
    }
    await page.goto(base+'read?page='+encodeURIComponent(bare+'/v3'))
    await id('reader-failed').waitFor()
    for(const action of ['reader-share','reader-copy-link','reader-copy-text']) assert.equal(await id(action).count(),0)
    await page.setViewportSize({width:320,height:568})
    await page.addInitScript(()=>{
      if(location.search.includes('compare%2Fv'))Object.defineProperty(navigator,'clipboard',{value:{writeText:async text=>{window.copied=text}}})
      if(location.search.includes('compare%2Fv2')){
        Object.defineProperty(navigator,'share',{value:async data=>{
          window.shared=data
          throw new DOMException('Cancelled','AbortError')
        }})
      }else if(location.search.includes('compare%2Fv4')){
        Object.defineProperty(navigator,'share',{value:undefined})
      }
    })
    await page.goto(base+'read?page='+encodeURIComponent(bare+'/v2'))
    await id('reader-share').filter({hasText:'Share'}).waitFor()
    await id('reader-page').evaluate(e=>e.scrollTop=500)
    assert.ok(await id('reader-page').evaluate(e=>e.scrollTop>400))
    for(const name of ['reader-close','reader-share','reader-copy-link','reader-copy-text']){
      const b=await id(name).boundingBox()
      assert.ok(b.y>=0 && b.y<60 && b.height>=44 && b.x>=0 && b.x+b.width<=320)
    }
    await id('reader-share').click()
    assert.deepEqual(await page.evaluate(()=>window.shared),{url:'https://choir.news'+bare+'/v2'})
    assert.ok(await id('reader-page').evaluate(e=>e.scrollTop>400))
    await id('reader-copy-text').click()
    assert.equal(await page.evaluate(()=>window.copied),'Revision 2 content. '.repeat(300))
    await id('reader-copy-link').click()
    assert.equal(await page.evaluate(()=>window.copied),'https://choir.news'+bare+'/v2')
    await page.setViewportSize({width:1440,height:900})
    await page.goto(base+'read?page='+encodeURIComponent(bare+'/v4'))
    await id('reader-title').filter({hasText:'Edition 4'}).waitFor()
    assert.match(await id("close-reader").getAttribute("aria-label"),/Edition 4/)
    assert.equal(await id('frame-reader').getByRole('button',{name:/^Close/}).count(),1)
    assert.equal(await id('frame-reader').getByText('Edition 4',{exact:true}).count(),1)
    for(const control of ['reader-close','reader-back','keep-revision','reader-queue','reader-larger','reader-kicker','reader-slug'])
      assert.equal(await id(control).count(),0)
    assert.match(await id('reader-previous-version').getAttribute('href'),/compare[/]v2$/)
    const front='**/api/platform/publications/front**'
    await page.route(front,r=>r.fulfill({json:{stories:[{title:'Compare',dek:'Open',latest_revision:4,route:{bare,permalink:bare+'/v4'},image_url:'https://choir.news/test-art.png',image_alt:'Harbour',image_provenance:{ai_generated:true}},
      ...['east','west'].map(title=>({title,dek:'Open',latest_revision:1,route:{bare:bare+title,permalink:bare+title+'/v1'}}))]}}))
    await page.goto(base+'paper')
    await id('paper-art-0').waitFor()
    await id('radio-visual-stage').waitFor({state:'attached'})
    assert.match(await id('paper-read-0').innerText(),/AI illustration/)
    await id('zoom-paper').click()
    const positions=async()=>Promise.all([0,1,2].map(n=>id('paper-read-'+n).boundingBox()))
    await page.waitForFunction(()=>{
      const shape=n=>document.querySelector('[data-testid=paper-field-'+n+'] svg')?.getAttribute('viewBox')?.split(' ')[2]
      return Number(shape(0))>Number(shape(1))*1.5
    })
    const [lead,left,other]=await positions()
    assert.ok((await id('paper-art-0').boundingBox()).width<lead.width/2)
    const mark=await id('bar-mark').boundingBox()
    await id('ask-draft').click()
    await id('ask-panel').waitFor()
    assert.equal((await id('bar-mark').boundingBox()).x,mark.x)
    await id('ask-close').click()
    assert.ok(lead.width>left.width && left.y===other.y && left.x<other.x)
    await page.setViewportSize({width:390,height:844})
    await id("zoom-paper").waitFor({state:"detached"})
    await page.setViewportSize({width:375,height:568})
    await page.waitForFunction(()=>{const h=document.querySelector('[data-testid=paper-art-0]')?.getBoundingClientRect().height;return h>0&&h<=140})
    const [,one,two]=await positions()
    assert.ok(one.x===two.x && one.y<two.y)
    await page.setViewportSize({width:1440,height:900})
    await id('zoom-paper').click()
    await id('paper-read-0').click()
    await id('reader-title').waitFor()
    await id('reader-art-credit').filter({hasText:'Harbour · CC BY'}).waitFor()
    const right=await id('raise-paper').boundingBox()
    await id('raise-paper').click({position:{x:right.width-10,y:10}})
    await id('close-paper').click()
    await id('frame-paper').waitFor({state:'detached'})
    await id('reader-title').filter({hasText:'Edition 4'}).waitFor()
    assert.match(await id("close-reader").getAttribute("aria-label"),/Edition 4/)
    await page.waitForFunction(()=>document.activeElement?.closest('[data-testid=frame-reader]'))
    await page.goto(base+'read?page='+encodeURIComponent(bare+'/v4'))
    await id('reader-title').waitFor()
    await id('reader-copy-link').click()
    assert.equal(await id('reader-share').count(),0)
    assert.equal(await page.evaluate(()=>window.copied),'https://choir.news'+bare+'/v4')
    await id('close-reader').press('Enter')
    await id('frame-reader').waitFor({state:'detached'})
    await page.unroute(front)
    console.log('ok revision identity, clean story header and independent Paper close')
  }finally{await page.unroute(match,resolve)}
}
