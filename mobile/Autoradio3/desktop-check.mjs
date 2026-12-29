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
  await page.goto(base+'paper')
  await id('move-paper').waitFor()
  const home=await box('home'), paper=await box('paper')
  await drag('move-paper',-60,40)
  const moved=await box('paper')
  assert.ok(moved.x<paper.x && moved.y>paper.y)
  await drag('size-paper',-70,-60)
  const sized=await box('paper')
  assert.ok(sized.width<moved.width && sized.height<moved.height)
  assert.deepEqual(await box('home'),home)
  await page.reload()
  await id('move-paper').waitFor()
  assert.deepEqual(await box('paper'),sized)
  await id('adjust-paper').press('Enter')
  await id('left-paper').press('Enter')
  assert.equal((await box('paper')).x,sized.x-24)
  await id('right-paper').press('Enter')
  await id('wider-paper').press('Enter')
  assert.ok((await box('paper')).width>sized.width)
  await id('narrower-paper').press('Enter')
  await id('adjust-paper').press('Enter')
  assert.deepEqual(await box('paper'),sized)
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
      route:{path:bare,state:'active',bare,permalink:bare+'/v'+revision},publication:{kind:'story',state:'published',id:'edition',title:'Edition '+revision,slug:'compare'},
      version:{revision,id:'ver-'+revision,content_hash:'a',source_revision_hash:'b',projection_hash:'c',manifest_hash:'d',published_at:'2026-12-27T20:00:00Z'},nav:{revision,prev:revision===4?2:0},
      citations:[],artifact:{body_doc:{schema:'choir.texture_doc.v1'},manifest_id:'test',media_type:'text/plain',render_model:[],content:('Revision '+revision+' content. ').repeat(300)},references:[]
    }})
  }
  await page.route(match,resolve)
  try{
    await page.goto(base+'read?page='+encodeURIComponent(bare+'/v3'))
    await id('reader-failed').waitFor()
    await page.goto(base+'read?page='+encodeURIComponent(bare+'/v4'))
    await id('keep-revision').click()
    const pinned=id('pinned-'+bare+'/v4')
    await pinned.waitFor()
    await page.waitForFunction(()=>document.activeElement?.closest('[data-testid]')?.closest('[data-testid^="frame-/pub/"]'))
    await pinned.evaluate(el=>el.scrollTop=220)
    await id('raise-reader').click({position:{x:10,y:8}})
    await id('compare-previous').click()
    await id('reader-title').filter({hasText:'Edition 2'}).waitFor()
    assert.match(await pinned.innerText(),/Revision 4 content/)
    assert.equal(await pinned.evaluate(el=>el.scrollTop),220)
    assert.equal(new URL(page.url()).searchParams.get('page'),bare+'/v2')
    await id('raise-'+bare+'/v4').click({position:{x:740,y:6}})
    await id('close-'+bare+'/v4').click()
    await page.waitForFunction(()=>document.activeElement?.closest('[data-testid=frame-reader]'))
    const front='**/api/platform/publications/front**'
    await page.route(front,r=>r.fulfill({json:{stories:[{title:'Compare',dek:'Open',latest_revision:4,route:{bare,permalink:bare+'/v4'}}]}}))
    await page.goto(base+'paper')
    await id('paper-read-0').click()
    await id('keep-revision').waitFor()
    const right=await id('raise-paper').boundingBox()
    await id('raise-paper').click({position:{x:right.width-10,y:10}})
    await id('close-paper').click()
    await id('frame-paper').waitFor({state:'detached'})
    await id('reader-title').filter({hasText:'Edition 4'}).waitFor()
    await page.waitForFunction(()=>document.activeElement?.closest('[data-testid=frame-reader]'))
    await page.goto(base+'read?page='+encodeURIComponent(bare+'/v4'))
    await id('keep-revision').click()
    await id('raise-reader').press('Enter')
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='adjust-reader')
    await id('reader-close').press('Enter')
    await page.waitForFunction(()=>document.activeElement?.closest('[data-testid^="frame-/pub/"]'))
    await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))))
    assert.equal(await page.evaluate(()=>document.activeElement?.dataset.testid),'adjust-'+bare+'/v4')
    await page.unroute(front)
    console.log('ok pinned revision identity, comparison and independent scroll')
  }finally{await page.unroute(match,resolve)}
}
