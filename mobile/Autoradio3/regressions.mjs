import {checkTransport,checkBackground,installSessionProbe} from './background-check.mjs'
// Fixture/interception regressions for the clean Exact 3 Autoradio Web client.
// Usage: BASE=http://127.0.0.1:8788 node regressions.mjs
// The empty-overlap and stale-response fixtures are test doubles only, kept in
// this harness; they are never shipped in the app or served by Choir.

import fs from 'node:fs';
import { execFileSync } from 'node:child_process';
import path from 'node:path';

// STATIC_WEB=/path/to/static-build runs only intercepted fixtures, offline.
const repoFrontend = process.env.FRONTEND || path.resolve(import.meta.dirname, '../../frontend');
const pnpm = path.join(repoFrontend, 'node_modules/.pnpm');
const playwrightDir = fs.readdirSync(pnpm).find((name) => name.startsWith('playwright@'));
const { chromium } = await import(path.join(pnpm, playwrightDir, 'node_modules/playwright/index.mjs'));
const base = process.env.BASE || (process.env.STATIC_WEB ? 'https://choir.news' : 'http://127.0.0.1:8788');

async function dragQueue(page,from,to){
  const grip=page.getByTestId('radio-next-grip-'+from)
  await grip.scrollIntoViewIfNeeded()
  const a=await grip.boundingBox()
  const x=a.x+a.width/2,y=a.y+a.height/2
  await page.mouse.move(x,y)
  await page.mouse.down()
  await page.mouse.move(x,y+(to-from)*(await page.getByTestId('radio-next-'+from).boundingBox()).height,{steps:12})
  await page.mouse.up()
}

function check(ok, message) {
  if (!ok) throw new Error(`regression failed: ${message}`);
  console.log(`ok: ${message}`);
}

const staticRoot = process.env.STATIC_WEB && path.resolve(process.env.STATIC_WEB);
const prefix = '';
async function fixturePage(context) {
  const page = await context.newPage();
  if (staticRoot) await page.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin !== new URL(base).origin) return route.abort();
    // Exercise the actual signed-out layout. On an untrusted origin the
    // client refuses cookie access, so no notice is mounted.
    if(url.pathname==='/auth/session')return route.fulfill({json:{authenticated:false}})
    if (url.pathname.startsWith('/api/') || url.pathname.startsWith('/mesm-tts/')) return route.abort();
    const local=url.pathname;
    const file = path.resolve(staticRoot, '.' + (local === '/' ? '/index.html' : local));
    if (file.startsWith(staticRoot + path.sep) && fs.existsSync(file) && fs.statSync(file).isFile()) {
      return route.fulfill({ path: file });
    }
    if (/^\/(radio|paper|shows|read|privacy|terms|support|contact|recover|signin\/email|pub\/texture\/|p\/)/.test(local)) {
      return route.fulfill({ path: path.join(staticRoot, 'shell.html') });
    }
    return route.abort();
  });
  if (staticRoot) {
    const root = path.resolve(process.env.MESM_ROOT);
    await page.route(base + '/mesm-tts/**', r => {
      const file = path.resolve(root, new URL(r.request().url()).pathname.slice('/mesm-tts/'.length));
      if (!file.startsWith(root + path.sep) || !fs.existsSync(file)) return r.abort();
      return r.fulfill({path:file, contentType: (file.endsWith('.mjs') || file.endsWith('.js')) ? 'text/javascript' : file.endsWith('.wasm') ? 'application/wasm' : 'application/octet-stream'});
    });
  }
  return page;
}

const browser = await chromium.launch({ headless: true });
try {
  if(staticRoot){
    const context=await browser.newContext({viewport:{width:390,height:844}})
    const page=await fixturePage(context)
    // Replace only this fixture's named export, leaving the real bundle and data intact.
    await page.route('**/exact-app-modules/*/index.mjs',r=>r.fulfill({contentType:'text/javascript',body:`
      import * as actual from './index.mjs?original'
      export * from './index.mjs?original'
      let failed=false
      export function prepareQueue(front, clips){
        if(front.stories.length && !failed){failed=true;throw Error('Injected projection failure')}
        return actual.prepareQueue(front, clips)
      }`}))
    let reads=0
    await page.route('**/api/platform/publications/front**',r=>{
      reads++
      return r.fulfill({json:{stories:[{title:'Fresh air',dek:'News',latest_revision:1,route:{bare:'/pub/texture/fresh',permalink:'/pub/texture/fresh/v1'}}]}})
    })
    await page.route('**/api/platform/podcast-clips**',r=>r.fulfill({json:{clips:[],generated_at:''}}))
    await page.goto(base+prefix+'/?app=1')
    await page.getByTestId('radio-retry').click({timeout:4000})
    await page.getByTestId('radio-onair-title').filter({hasText:'Fresh air'}).waitFor({timeout:4000})
    check(reads===1,'a failed projection retries the same front without fetching again')
    await context.close()
  }
  {
    const context = await browser.newContext({viewport:{width:390,height:844}})
    const page = await fixturePage(context)
    let listener='one'
    await page.route('**/auth/session', r=>r.fulfill({json:{authenticated:true,user:{id:listener,email:'listener@example.invalid'}}}))
    await page.route('**/api/platform/podcast-clips**',r=>r.fulfill({json:{clips:[],generated_at:''}}))
    const bare='/pub/texture/shore'
    await page.route('**/api/platform/publications/front**',r=>r.fulfill({json:{sections:[{id:'science',label:'Science'}],stories:[{title:'Along the shore',dek:'Morning report',latest_revision:1,route:{bare,permalink:bare+'/v1'}}]}}))
    await page.goto(base+prefix+'/paper?edition=mine')
    const id=name=>page.getByTestId(name)
    await id('paper-choose-topics').click({timeout:4000})
    await id('topic-text').fill('Sailing')
    await id('topics-done').click()
    await id('edition-empty').waitFor({timeout:4000})
    await page.reload()
    await id('edition-empty').waitFor({timeout:4000})
    check(await page.getByText('Sailing',{exact:true}).count()===1,'personal front survives reload for the listener')
    listener='two'
    await page.reload()
    await id('paper-choose-topics').waitFor({timeout:4000})
    check(!await page.getByText('Sailing',{exact:true}).count(),'a new listener sees no previous topics')
    await context.close()
  }
  // Exercise the public summary path with a failed clip catalogue and real Heart assets.
  {
    const context = await browser.newContext({ viewport: { width: 430, height: 932 } });
    const page = await fixturePage(context);
    const stories = Array.from({length:18}, (_, i) => {
      const bare = '/pub/texture/summary-' + i;
      return {sections:i===3?['science']:[],title:'Report ' + i, dek:'A local library is staying open later this evening.', latest_revision:1, route:{bare, permalink:bare+'/v1'}};
    });
    // Report 1 spans drag, removal, delayed Reader, pause, resume and Paper.
    // A five-second utterance can end mid-journey, legitimately changing
    // the source before the same-track assertions. Keep real playback.
    stories[1].dek += ' The reading room will stay open until ten on weekdays throughout the winter. Students can reserve a desk on arrival. The new schedule starts on Monday and continues through March.'
    // Sections have their own results, including rows outside the radio feed.
    let failedOnce=false
    const sections=[{id:'tech_ai',label:'Technology'},{id:'science',label:'Science'}]
    const extra={...stories[0],dek:stories[1].dek,title:'Section exclusive',route:{bare:'/pub/texture/extra',permalink:'/pub/texture/extra/v1'}}
    await page.route('**/api/platform/publications/front**', r => {
      const section=new URL(r.request().url()).searchParams.get('section')
      const cursor=new URL(r.request().url()).searchParams.get('cursor')
      if(section==='tech_ai' && !cursor) return r.fulfill({json:{stories:[],next_cursor:'p2+/='}})
      if(section==='tech_ai' && cursor!=='p2+/=') return r.fulfill({status:400,body:'Invalid cursor'})
      if(section==='science' && !failedOnce) {
        failedOnce=true
        return r.fulfill({status:503,body:'Unavailable'})
      }
      return r.fulfill({json:section ? {stories:section==='tech_ai'?[extra,...stories]:[]} : {stories,sections}})
    });
    await page.route('**/api/platform/podcast-clips**', r => r.fulfill({status:503,body:'Unavailable'}));
    await page.goto(base + prefix + '/?app=1');
    await page.waitForSelector('[data-testid="radio-next-6"]', {timeout:5000});
    check((await page.locator('[data-testid="radio-up-next"]').innerText()).includes(' · 17'), 'seventeen upcoming summaries despite failed podcast catalogue');
    check(await page.getByTestId("radio-next-7").count()===0,"queue initially shows seven rows")
    check(await page.getByTestId("radio-next-read-0").getAttribute("aria-label")==="Read story: Report 1","Read names just the story")
    check(!/Story summary|FRONT v|CLIP v|in the deck/i.test(await page.locator('body').innerText()),"No generated categories or revision badges")
    for(const width of [320,390,430]){
      await page.setViewportSize({width,height:932})
      for(const n of [0,1]){
        check(await page.getByTestId('radio-next-'+n).evaluate((row,n)=>{
          const r=row.getBoundingClientRect(), buttons=[...row.querySelectorAll('button')]
          const index=getComputedStyle(buttons[0].previousElementSibling)
          const kind=row.querySelector('[data-testid="next-kind-'+n+'"]')
          if(index.textAlign!=='center'||index.fontVariantNumeric!=='tabular-nums'||
            kind || /Summary|Headline/.test(row.innerText)) return false
          let edge=r.left
          return r.height===54 && r.right<=innerWidth && buttons.length===3 && row.querySelector('[data-testid^=radio-next-grip-]')?.getBoundingClientRect().width>=44 && buttons.every(b=>{
            const t=b.getBoundingClientRect(), left=edge
            edge=t.right
            return t.width>=44 && t.height>=44 && t.left>=left-0.1 && t.right<=r.right+0.1 && t.top>=r.top && t.bottom<=r.bottom && b.getAttribute('aria-label')?.includes('Report '+(n+1))
          })
        },n),'54px queue row '+n+' with separate named touch targets at '+width)
      }
    }
    await page.getByTestId('radio-next-remove-6').press('Enter')
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='radio-next-play-6',null,{timeout:2500})
    check((await page.getByTestId('radio-next-6').textContent()).includes('Report 8'),'removing seventh row focuses newly visible successor')
    await page.reload()
    await page.getByTestId('radio-next-6').waitFor({timeout:5000})
    const queueField=page.getByTestId('radio-queue-card')
    await page.waitForFunction(()=>{
      const view=document.querySelector('[data-testid=radio-axis-view]')
      const rows=document.querySelector('[data-testid=radio-queue]')
      const field=document.querySelector('[data-testid=radio-queue-card]')
      return view && rows && rows.clientHeight>400 && view.clientHeight===rows.clientHeight &&
        field?.querySelectorAll('path').length===9 && field.querySelector('[data-testid=field-strokes]')
    },null,{timeout:3000})
    check(await queueField.evaluate(el=>{
      const panel=el.parentElement
      const rows=panel.querySelectorAll('[data-testid=radio-next-0],[data-testid=radio-heard-section]')
      return rows.length===2 && [...rows].every(row=>getComputedStyle(row).backgroundColor==='rgba(0, 0, 0, 0)') &&
        el.querySelectorAll('path').length===9 && el.querySelectorAll('[data-testid=field-strokes]').length===1
    }),'Up next and Heard share one painted queue')
    const axis=page.getByTestId('radio-axis-view')
    const settledAxis=()=>axis.evaluate(async el=>{
      await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))
      await Promise.allSettled(el.getAnimations().map(a=>a.finished))
    })
    await settledAxis()
    check(await axis.evaluate(el=>getComputedStyle(el).transitionProperty==='none'),'initial queue measurement is still')
    const turn=async heard=>{
      const button=page.getByTestId(heard?'radio-axis-next':'radio-axis-prev')
      await button.press('Enter',{timeout:2500})
      await page.waitForFunction(heard=>{
        const view=document.querySelector('[data-testid=radio-axis-view]')
        const pane=document.querySelector(heard?'[data-testid=radio-heard-section]':'[data-testid=radio-queue]')
        return document.querySelector('[data-testid=radio-page]').scrollLeft===0 && !pane.inert && Math.abs(pane.getBoundingClientRect().left-view.getBoundingClientRect().left)<1
      },heard,{timeout:2500})
      await settledAxis()
      check(await button.evaluate(b=>b===document.activeElement && b.getAttribute('aria-pressed')==='true'),'keyboard selects '+(heard?'Heard':'Up next'))
    }
    const scrollRadio=page.getByTestId('radio-page')
    await page.setViewportSize({width:430,height:568})
    await scrollRadio.evaluate(el=>el.scrollTop=260)
    const initialHeight=(await queueField.boundingBox()).height
    await turn(true)
    check(await axis.evaluate(el=>{
      const s=getComputedStyle(el)
      return s.transitionProperty==='height' && s.transitionDuration==='0.2s' && s.transitionTimingFunction==='ease'
    }),'Radio axis uses Exact 2 height timing')
    check(Math.abs(await scrollRadio.evaluate(el=>el.scrollTop)-260)<1,'switching to Heard retains the outer Radio position')
    check(await page.getByTestId('radio-queue').evaluate(el=>el.inert) && (await queueField.boundingBox()).height<initialHeight-300,'empty Heard owns the card height and excludes upcoming controls')
    await axis.evaluate(el=>el.scrollTo({left:0,behavior:'instant'}))
    await page.waitForFunction(()=>document.querySelector('[data-testid=radio-heard-section]').inert,null,{timeout:2500})
    await settledAxis()
    check(Math.abs((await queueField.boundingBox()).height-initialHeight)<1,'horizontal scroll restores the queue field')
    await page.getByTestId('radio-next-all').click()
    await settledAxis()
    await scrollRadio.evaluate(el=>el.scrollTop=270)
    await turn(true)
    await turn(false)
    check(Math.abs(await scrollRadio.evaluate(el=>el.scrollTop)-270)<1 && await page.getByTestId('radio-next-16').count()===1,'expanded queue and outer position survive both pane switches')
    await page.getByTestId('radio-next-all').click()
    await settledAxis()
    await page.setViewportSize({width:430,height:932})
    const radioPage=page.getByTestId('radio-page')
    await radioPage.evaluate(el=>el.scrollTo({top:el.scrollHeight,behavior:'instant'}))
    await page.waitForFunction(()=>{
      const rect=tag=>document.querySelector('[data-testid="'+tag+'"]').getBoundingClientRect()
      const gap=rect('signedout-banner').top-rect('radio-axis-view').bottom
      return gap>=12 && gap<=120 && Math.abs(rect('radio-page').bottom-innerHeight)<1
    },null,{timeout:3000})
    check(true,'Radio scrolls behind the lens and stops with the queue just above the notice')
    await radioPage.evaluate(el=>el.scrollTo({top:0,behavior:'instant'}))
    const bloom=page.getByTestId('onair-bloom')
    const palette=JSON.parse(fs.readFileSync(new URL('../AutoradioLab/themes/rothko.json',import.meta.url)))
    const bloomAt=async value=>page.waitForFunction(value=>{
      const node=document.querySelector('[data-testid=onair-bloom]')
      return node && Number(getComputedStyle(node).opacity)===value
    },value,{timeout:3000})
    await bloomAt(0)
    const pageWash=await page.getByTestId('page-field').elementHandle()
    const transparent=tag=>page.getByTestId(tag).evaluate(el=>getComputedStyle(el).backgroundColor==='rgba(0, 0, 0, 0)')
    const covered=tag=>page.getByTestId(tag).evaluate(el=>el.isConnected && getComputedStyle(el).opacity==='0')
    await installSessionProbe(page)
    await page.locator('[data-testid="radio-play"]').click();
    await page.waitForFunction(() => (document.querySelector('audio')?.currentTime ?? 0) > 0.15, null, {timeout:10000});
    await bloomAt(palette.field.stateBloom)
    check(await bloom.evaluate((el,t)=>{
      const base=document.querySelectorAll('[data-testid=onair-field] path')
      const lit=[...el.querySelectorAll('path')]
      const rgb=hex=>'rgb('+hex.slice(1).match(/../g).map(x=>parseInt(x,16)).join(', ')+')'
      const fillAlpha=s=>{const m=s.match(/^rgba\([^,]+,[^,]+,[^,]+,\s*([^)]+)\)$/);return m?Number(m[1]):1}
      return el.querySelectorAll('svg').length===1 && lit.length===base.length && lit.length>0 && !el.querySelector('img,[data-testid=field-strokes]') &&
        lit.every((p,i)=>p.getAttribute('d')===base[i].getAttribute('d') && Math.abs(fillAlpha(getComputedStyle(p).fill)-fillAlpha(getComputedStyle(base[i]).fill))<0.005) &&
        getComputedStyle(lit.at(-1)).fill===rgb(t.field.fieldElevated) && getComputedStyle(lit[0]).fill!==rgb(t.field.fieldElevated)
    },palette),'playing light reuses the measured coats without a second wash')
    await page.emulateMedia({reducedMotion:'reduce'})
    await bloomAt(0)
    await page.emulateMedia({reducedMotion:'no-preference'})
    await bloomAt(palette.field.stateBloom)
    check(!await page.locator('audio').evaluate(a=>a.paused),'Reduce Motion suppresses only the playing light')

    check(await page.locator('audio').evaluate(a=>a.duration>1 && a.src.startsWith('blob:')), 'real local Mesm summary advances');
    let releaseFirst;
    const gate = new Promise(resolve => { releaseFirst = resolve; });
    const isFirst = event => new URL(event.url()).searchParams.get('route') === stories[0].route.bare;
    let cancelled = false;
    page.on('requestfailed', request => {
      if (isFirst(request) && request.failure()?.errorText === 'net::ERR_ABORTED') cancelled = true;
    });
    const received = page.waitForRequest(isFirst, {timeout:5000});
    await page.route('**/api/platform/publications/resolve*', async request => {
      const target = new URL(request.request().url()).searchParams.get('route');
      const story = [...stories,extra].find(row => row.route.bare === target || row.route.permalink === target);
      if (!story) return request.abort();
      const route = story.route.bare
      const revision = target===story.route.permalink ? story.latest_revision : 4
      const first = story === stories[0];
      if (first) await gate;
      const resolvedFixture = {
        route: { path: route, state: 'active', bare: route, permalink: `${route}/v${revision}` },
        publication: { id: route, title: story === stories[14] ? '' : story.title, slug: 'fixture-version', state: 'published', kind: 'story' },
        version: { id: route + '/v'+revision, revision, content_hash: 'a', source_revision_hash: 'b', projection_hash: 'c', manifest_hash: 'd', published_at: '2026-12-27T20:00:00Z' },
        artifact: {
          manifest_id: 'artman-fixture', media_type: 'text/plain; charset=utf-8', content: '# ' + story.title,
          body_doc: { schema: 'choir.texture_doc.v1' },
          render_model: [{ id: 'block-1', kind: 'heading', text: '# ' + story.title, start: 0, end: 15, span_id: 'obj:choir.retrieval_span:fixture', text_hash: 'sha256:fixture' }],
        },
        citations: [],
      };
      if (story === stories[4]) {
        const block=resolvedFixture.artifact.render_model[0]
        resolvedFixture.artifact.render_model=Array.from({length:40},(_,n)=>({
          ...block,id:'paragraph-'+n,kind:'paragraph',text:'Paragraph '+n+'. A library is staying open later this evening.'
        }))
      }
      await request.fulfill({json:resolvedFixture});
    });
    const openStory = () => page.getByTestId('radio-onair-cta').click();
    await openStory();
    await page.getByTestId('reader-loading').waitFor({timeout:5000});
    await received;
    await page.getByTestId('reader-close').click();
    await page.locator('audio').evaluate(a=>{a.currentTime=a.duration-0.1});
    await page.waitForFunction(()=>document.querySelector('[data-testid="radio-onair-title"]')?.textContent === 'Report 1' && (document.querySelector('audio')?.currentTime ?? 0)>0.15, null, {timeout:10000});
    check(await page.locator('[data-testid="radio-heard-count"]').innerText()==='1', 'automatic advance plays the next summary');
    await checkBackground(page,"Report 1")
    await checkTransport(page)
    const playingNode=await page.locator('audio').elementHandle()
    const beforeMove=await playingNode.evaluate(a=>[a.src,a.currentTime])
    await dragQueue(page,1,0)
    await page.waitForFunction(([node,src,t])=>node.isConnected && !node.paused && node.src===src && node.currentTime>t,[playingNode,...beforeMove],{timeout:2000})
    check(await page.getByTestId('radio-next-0').innerText().then(t=>t.includes('Report 3')),'Dragging preserves audio')
    const beforeRemove=await playingNode.evaluate(a=>a.currentTime)
    await page.getByTestId('radio-next-remove-2').press('Enter',{timeout:2500})
    check(await page.getByTestId('radio-next-play-2').evaluate(el=>el===document.activeElement) && (await page.getByTestId('radio-next-2').innerText()).includes('Report 5'),'removing Report 4 focuses its successor')
    check(await playingNode.evaluate((a,t)=>a===document.querySelector('audio') && !a.paused && a.currentTime>=t,beforeRemove) && await page.getByTestId('radio-heard-count').innerText()==='1','removal preserves playing node, position and Heard')
    const second = await page.locator('audio').getAttribute('src');
    await openStory();
    await page.getByTestId('reader-title').waitFor({timeout:5000});
    check(await transparent('reader-window') && await covered('radio-page') && await pageWash.evaluate(el=>el.isConnected),'reader exposes the page wash with Radio hidden')
    check(await page.getByTestId('reader-title').innerText() === 'Report 1', 'summary reader opens B before A returns');
    const delivered = cancelled ? null : page.waitForResponse(isFirst, {timeout:5000});
    releaseFirst();
    if (cancelled) check(cancelled, 'browser cancelled pending A before B opened');
    else check((await delivered).ok(), 'browser received delayed A after opening B');
    const position = await page.locator('audio').evaluate(a => a.currentTime);
    await page.waitForFunction(({second,position}) => {
      const audio = document.querySelector('audio');
      return audio?.src === second && !audio.paused && audio.currentTime > position + 0.25;
    }, {second,position}, {timeout:5000});
    check(await page.getByTestId('reader-title').innerText() === 'Report 1', 'superseding A leaves reader B and its playing summary intact');
    // Reading a different front story must not cue it, reset playback or lose the list.
    await page.getByTestId('reader-close').click()
    await page.getByTestId('radio-play').click()
    await page.waitForFunction(()=>document.querySelector('audio')?.paused)
    await bloomAt(0)
    await checkBackground(page,'Report 1',true)
    check(true,'pause dims the on-air card')
    await page.locator('audio').evaluate(a=>{
      a.play=()=>new Promise(resolve=>{window.resumePending=resolve})
    })
    await page.getByTestId('radio-play').click()
    await page.waitForFunction(()=>!!window.resumePending,null,{timeout:3000})
    await page.waitForTimeout(250)
    check(await bloom.evaluate(el=>getComputedStyle(el).opacity==='0'),'pending resume leaves the card dim')
    await page.getByTestId('radio-play').click()
    await page.locator('audio').evaluate(a=>{delete a.play;window.resumePending()})
    const prior=await page.locator('audio').evaluate(a=>[a.src,a.currentTime])
    await page.getByTestId('bar-mark').click()
    await page.getByTestId('launcher-search').fill('Report 12')
    await page.getByTestId('launcher-hit').press('Enter')
    await page.getByTestId('reader-title').waitFor()
    check(await page.getByTestId('reader-title').innerText()==='Report 12' && await page.locator('audio').evaluate((a,src)=>a.paused && a.src===src,prior[0]),'Simplex search opens a headline by keyboard without changing the paused player')
    await page.getByTestId('bar-mark').click()
    await page.getByTestId('launcher-search').fill('Report 13')
    await page.getByTestId('launcher-hit').press('Enter')
    await page.waitForFunction(()=>document.querySelector('[data-testid=reader-title]')?.textContent==='Report 13',null,{timeout:3000})
    check(await page.getByTestId('reader-title').count()===1,'a second launcher search replaces the open reader')
    await page.getByTestId('reader-close').click()
    await page.getByTestId('bar-mark').click()
    await page.getByTestId('menu-paper').click({timeout:2500})
    const frontPath=prefix+'/paper'
    await page.getByTestId('paper-title').waitFor()
    check(new URL(page.url()).pathname===frontPath,'Simplex opens the public front at its own address')
    const paper = page.getByTestId('paper-page')
    check(await transparent('paper-page') && await covered('radio-page'),'Paper exposes the wash without Radio behind it')
    await page.getByTestId('paper-read-17').waitFor()
    await paper.evaluate(el=>el.scrollTop=900)
    await page.waitForFunction(()=>document.querySelector('[data-testid="paper-page"]').scrollTop===900,null,{timeout:2000})
    await page.getByTestId('paper-read-14').scrollIntoViewIfNeeded()
    const paperOffset=await paper.evaluate(el=>el.scrollTop)
    check(paperOffset>0 && await paper.evaluate(el=>el.scrollWidth<=el.clientWidth),'front scrolls vertically without overflow')
    await page.getByTestId('bar-mark').click()
    await page.getByTestId('menu-close').click()
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='bar-mark',null,{timeout:2000})
    check(await paper.evaluate(el=>el.scrollTop)===paperOffset,'closing Simplex restores its trigger without moving the front')
    await page.getByTestId('paper-read-14').click()
    await page.getByTestId('reader-title').waitFor()
    check(await covered('paper-page') && await covered('radio-page') && await transparent('reader-window'),'reader over Paper hides both retained pages')
    check(await page.getByTestId('reader-title').innerText()==='Report 14','front supplies only the matching headline when the resolved title is empty')
    await page.getByTestId('reader-window').waitFor()
    check(decodeURIComponent(new URL(page.url()).pathname)===stories[14].route.permalink,'Paper pins the displayed revision even with an empty resolved title')
    await page.goBack()
    await page.getByTestId('paper-read-14').waitFor()
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='paper-read-14',null,{timeout:2000})
    check(await paper.evaluate(async (el,offset)=>{
      for(let i=0;i<4;i++){
        await new Promise(requestAnimationFrame)
        if(Math.abs(el.scrollTop-offset)>=2) return false
      }
      return true
    },paperOffset),'front preserves the originating row and scroll position across frames')
    check(new URL(page.url()).pathname===frontPath && await page.locator('audio').evaluate((a,[src,t])=>a.paused && a.src===src && Math.abs(a.currentTime-t)<0.05,prior),'Back restores the front and preserves the paused player')
    // A new visit starts at zero even if the previous one ended far down the page.
    await page.goBack()
    check(new URL(page.url()).pathname===prefix+"/", "browser Back returns from the front to radio")
    await page.getByTestId('radio-play').click({timeout:3000})
    await page.waitForFunction(()=>!document.querySelector('audio')?.paused)
    check(await page.getByTestId('bar-play').evaluate(el=>el.clientWidth===52 && el.clientHeight===48 && !!el.querySelector('svg') && el.innerText.includes('Pause')), 'playing bar shows a captioned 52 by 48 Pause control')
    await page.evaluate(()=>{window.frontMark=document.querySelector('[data-testid=bar-mark] svg');window.frontAudio=document.querySelector('audio');window.frontTime=window.frontAudio.currentTime})
    await page.getByTestId('bar-mark').click()
    await page.getByTestId('bar-play').click({timeout:2500})
    await page.waitForFunction(()=>window.frontAudio.paused,null,{timeout:2000})
    check(await page.getByTestId('menu-sheet').isVisible(),'Pause works with Simplex open')
    await page.getByTestId('bar-play').click({timeout:2500})
    await page.waitForFunction(()=>!window.frontAudio.paused && window.frontAudio.currentTime>window.frontTime,null,{timeout:2500})
    check(await page.getByTestId('menu-sheet').isVisible(),'Play keeps Simplex open and resumes the same element')

    await page.getByTestId('menu-paper').click()
    await page.getByTestId('paper-read-1').waitFor()
    check(await page.getByTestId('bar-mark').evaluate(button=>{
      const r=button.getBoundingClientRect(), mark=button.firstElementChild.getBoundingClientRect()
      return window.frontMark===button.querySelector('svg') && !window.frontAudio.paused && getComputedStyle(button).width==="48px" && r.width>=44 && mark.width>0 && mark.height>0 &&
        Math.abs(r.left+r.width/2-mark.left-mark.width/2)<1 &&
        Math.abs(r.top+r.height/2-mark.top-mark.height/2)<1
    }), 'playing Paper bar centers its 48px Simplex button mark')
    await page.getByTestId('paper-read-1').click()
    await page.getByTestId('reader-title').waitFor()
    await page.goBack()
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='paper-read-1',null,{timeout:3000})
    check(await paper.evaluate(el=>el.scrollTop)===0,'fresh front visit ignores the prior scroll anchor')
    await page.waitForFunction(()=>window.frontAudio===document.querySelector('audio') && !window.frontAudio.paused && window.frontAudio.currentTime>window.frontTime+0.1,null,{timeout:3000})
    check(true,'same playing element advances through front, reader and browser Back')
    const movingTime=await page.locator('audio').evaluate(a=>a.currentTime)
    await page.getByTestId('paper-queue-4').press('Enter',{timeout:2500})
    check(await page.getByTestId('paper-read-4').evaluate(el=>el===document.activeElement),'keyboard re-add moves focus to the same story')
    await page.waitForFunction(t=>window.frontAudio===document.querySelector('audio') && !window.frontAudio.paused && window.frontAudio.currentTime>t && document.querySelector('[data-testid="radio-next-0"]').textContent.includes('Report 4'),movingTime,{timeout:2500})
    check(true,'Paper re-add leaves the same narration playing')
    await page.getByTestId('paper-radio').click()
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='bar-mark',null,{timeout:2000})
    await page.getByTestId('radio-play').click()
    await page.getByTestId('bar-mark').click()
    await page.getByTestId('menu-paper').click()
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='paper-radio',null,{timeout:2000})
    await page.getByTestId('section-tech_ai').click({timeout:2500})
    await page.getByTestId('paper-older').waitFor({timeout:3000})
    check(!await page.getByText('There are no stories here right now.').count(),'empty page with continuation is not exhausted')
    await page.getByTestId('paper-older').click()
    await page.getByText('Section exclusive',{exact:true}).waitFor({timeout:3000})
    check(new URL(page.url()).searchParams.get('section')==='tech_ai' && await page.locator('audio').evaluate((a,src)=>a.paused && a.src===src,prior[0]),'section uses its own feed without changing radio')
    const sectionAddress=page.url()
    const heldAudio=await page.locator('audio').elementHandle()
    check(await page.getByRole('button',{name:'Play summary next · Section exclusive',exact:true}).count()===1,'paper names the story and distinguishes its summary')
    await page.getByTestId('paper-queue-6').click({timeout:2500})
    check(await page.getByTestId('radio-next-0').textContent().then(t=>t.includes('Report 5')) && await page.getByTestId('radio-up-next').textContent().then(t=>t.includes('16')),'paper moves an existing upcoming story without duplicating it')
    await page.getByTestId('paper-queue-0').click({timeout:2500})
    check(await page.getByTestId('paper-read-0').evaluate(el=>el===document.activeElement),'section insertion moves focus to the same story')
    check(page.url()===sectionAddress && await heldAudio.evaluate((a,src)=>a.isConnected && a.paused && a.src===src,prior[0]),'a section choice preserves the page and paused player')
    check(await page.getByTestId('paper-queue-0').isDisabled() && await page.getByTestId('radio-up-next').textContent().then(t=>t.includes('17')),'the new section story can only be queued once')
    await page.getByTestId('paper-radio').click()
    await page.getByTestId('radio-next').click()
    await page.waitForFunction(()=>document.querySelector('audio')?.currentTime>0.1 && document.querySelector('[data-testid="radio-onair-title"]')?.textContent.includes('Section exclusive'),null,{timeout:10000})
    check(await page.getByTestId('radio-next-0').innerText().then(t=>t.includes('Report 5')),'Next plays the section summary before the previously promoted story')
    const sectionAudio=await page.locator('audio').elementHandle()
    const atOpen=await sectionAudio.evaluate(a=>a.currentTime)
    check(await page.getByTestId('radio-next-play-1').evaluate(el=>getComputedStyle(el).textAlign==='left'),'radio-next-read-1 aligns its headline with the metadata')
    await page.getByTestId('radio-next-read-1').press('Enter',{timeout:2500})
    await page.getByTestId('reader-title').waitFor({timeout:3000})
    check(await page.getByTestId('reader-title').innerText()==='Report 4' && await sectionAudio.evaluate((a,t)=>a===document.querySelector('audio') && !a.paused && a.currentTime>=t,atOpen),'queued headline opens its own article without restarting current playback')
    const queuedAddress=page.url()
    // Section exclusive has a multi-sentence summary that streams across 2 chunks.
    for (let step = 0; step < 4; step++) {
      const titleNow = await page.getByTestId('radio-onair-title').innerText();
      if (titleNow === 'Report 5') break;
      const curSrc = await page.locator('audio').evaluate(a => a.src);
      await page.locator('audio').evaluate(a => { a.currentTime = Math.max(0, a.duration - 0.1); });
      await page.waitForFunction(prevSrc => {
        const title = document.querySelector('[data-testid="radio-onair-title"]')?.textContent;
        const a = document.querySelector('audio');
        if (title === 'Report 5') return (a?.currentTime ?? 0) > 0.1;
        return a && a.src && a.src !== prevSrc && a.currentTime > 0.05;
      }, curSrc, { timeout: 10000 });
    }
    await page.waitForFunction(()=>document.querySelector('[data-testid="radio-onair-title"]')?.textContent==='Report 5' && document.querySelector('audio')?.currentTime>0.1,null,{timeout:10000})
    check(page.url()===queuedAddress && await page.getByTestId('reader-title').innerText()==='Report 4','automatic advance keeps the chosen upcoming article open')
    await page.getByTestId('reader-close').click()
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='radio-next-read-0',null,{timeout:2500})
    check((await page.getByTestId('radio-next-play-0').innerText()).includes('Report 4'),'Back finds the same upcoming story after its index changes')
    await page.getByTestId('radio-play').click()
    await page.waitForFunction(()=>document.querySelector('audio')?.paused)
    const pausedNode=await page.locator('audio').elementHandle()
    const savedTime=await pausedNode.evaluate(a=>a.currentTime)
    check(await page.getByTestId('radio-heard-read-0').evaluate(el=>getComputedStyle(el).textAlign==='left'),'radio-heard-read-0 aligns its headline with the metadata')
    await turn(true)
    const heardViewport=page.viewportSize()
    for(const width of [320,390,430]){
      await page.setViewportSize({width,height:844})
      await settledAxis()
      const metrics=await page.getByTestId('radio-heard-0').evaluate(row=>{
        const button=row.querySelector('button'), r=row.getBoundingClientRect(), b=button.getBoundingClientRect()
        const caption=button.querySelector('[data-testid="heard-kind-0"]')
        return {fits:!caption && !/Summary|Headline/.test(button.innerText),height:r.height,hit:b.height,inside:b.left>=0 && b.right<=innerWidth && Math.abs(b.left-r.left-6)<1 && Math.abs(b.width+6+44+8+6-r.width)<1 && row.querySelectorAll('button').length===2,
          name:button.getAttribute('aria-label'),border:getComputedStyle(row).borderTopWidth,
          pane:row.parentElement.clientHeight,count:row.parentElement.children.length}
      })
      check(metrics.fits && metrics.height===52 && metrics.hit===52 && metrics.inside && metrics.border==='0px' &&
        metrics.pane===24+52*metrics.count && ['Section exclusive','Played'].every(t=>metrics.name.includes(t)),
        'Heard row geometry and accessible story at '+width+' '+JSON.stringify(metrics))
    }
    await page.setViewportSize(heardViewport)
    await settledAxis()
    const heardTop=await scrollRadio.evaluate(el=>el.scrollTop)
    await page.getByTestId('radio-heard-read-0').press('Enter',{timeout:2500})
    await page.getByTestId('reader-title').waitFor({timeout:3000})
    check(await page.getByTestId('reader-title').innerText()==='Section exclusive','Heard opens the earlier story even outside the front listing')
    await page.goBack()
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='radio-heard-read-0',null,{timeout:2500})
    check(Math.abs(await scrollRadio.evaluate(el=>el.scrollTop)-heardTop)<1,'Heard Back preserves the outer Radio position')
    check(await pausedNode.evaluate((a,t)=>a===document.querySelector('audio') && a.paused && a.currentTime===t,savedTime),'browser Back restores Heard focus and paused position')
    // Fail if advancing replaces the article, resets its scroller or restores focus by index.
    await page.getByTestId('radio-play').click()
    await page.waitForFunction(()=>!document.querySelector('audio')?.paused)
    await turn(false)
    await page.getByTestId('radio-next-read-0').press('Enter')
    await page.getByTestId('reader-title').waitFor()
    const readerNode=await page.getByTestId('reader-page').elementHandle()
    const y=await readerNode.evaluate(el=>{el.scrollTop=480;return el.scrollTop})
    check(y>300 && await page.getByTestId('reader-title').innerText()==='Report 4','a long upcoming article is open below the fold')
    await pausedNode.evaluate(a=>{a.currentTime=a.duration-0.1})
    await page.waitForFunction(()=>document.querySelector('[data-testid="radio-onair-title"]')?.textContent==='Report 4' && document.querySelector('audio')?.currentTime>0.1,null,{timeout:10000})
    check(await readerNode.evaluate((el,y)=>el.isConnected && el.scrollTop===y,y) && page.url()===queuedAddress,'becoming current preserves the reader node, scroll and route')
    await page.getByTestId('reader-close').click()
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='radio-onair-cta',null,{timeout:2500})
    check((await page.getByTestId('radio-onair-cta').getAttribute('aria-label')).includes('Report 4'),'Back follows the story to the on-air reading action')
    await turn(true)
    await page.getByTestId('radio-heard-read-0').press('Enter')
    await page.getByTestId('reader-title').waitFor()
    check(await page.getByTestId('reader-title').innerText()==='Report 5','Heard opens the displaced on-air story')
    await page.locator('audio').evaluate(a=>{a.currentTime=a.duration-0.1})
    await page.waitForFunction(()=>document.querySelector('[data-testid="radio-heard-read-1"]')?.textContent.includes('Report 5') && document.querySelector('audio')?.currentTime>0.1,null,{timeout:10000})
    await page.getByTestId('reader-close').click()
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='radio-heard-read-1',null,{timeout:2500})
    check((await page.getByTestId('radio-heard-read-1').innerText()).includes('Report 5'),'Back restores the same Heard story after a new row arrives')
    await page.getByTestId('radio-play').click()
    await page.waitForFunction(()=>document.querySelector('audio')?.paused)
    const beforeChoice=await page.locator('audio').elementHandle()
    const beforeChoiceTime=await beforeChoice.evaluate(a=>a.currentTime)
    let hadleyRequests=0
    page.on('request',r=>{if(new URL(r.url()).pathname==='/mesm-tts/voices/hadley.pdn') hadleyRequests++})
    await page.getByTestId('bar-mark').click()
    await page.getByTestId('menu-settings').click()
    await page.getByTestId('voice-menu').click()
    await page.getByTestId('voice-hadley').press('Enter')
    await page.waitForFunction(()=>{const a=document.querySelector('[data-testid=voice-sample]');return a&&!a.paused&&a.currentTime>0.05},null,{timeout:15000})
    check(hadleyRequests===1,'voice choice plays a real sample')
    check(await page.evaluate(()=>!window.transport.play&&!window.transport.pause),'voice preview disarms programme transport')
    await page.getByTestId('menu-close').click()
    await page.getByTestId('voice-sample').waitFor({state:'detached'})
    check( await beforeChoice.evaluate((a,t)=>a===document.querySelector('audio') && a.paused && a.currentTime===t,beforeChoiceTime),'choosing Hadley preserves paused narration and closing Settings stops the sample')
    await page.reload()
    await page.getByTestId('bar-mark').click()
    await page.getByTestId('menu-settings').click()
    await page.getByTestId('voice-menu').click()
    check(await page.getByTestId('voice-hadley').getAttribute('aria-pressed')==='true' && hadleyRequests===1 && !await page.locator('audio').count(),'saved narrator survives reload without autoplay')
    await page.getByTestId('menu-close').click()
    await page.getByTestId('radio-play').click()
    await page.waitForFunction(()=>document.querySelector('audio')?.currentTime>0.1,null,{timeout:15000})
    check(hadleyRequests===2,'next briefing plays using the selected Hadley weights')
    const firstHadley=await page.locator('audio').evaluate(a=>a.currentSrc)
    await page.getByTestId('radio-next').click()
    await page.waitForFunction(src=>{const a=document.querySelector('audio');return a && a.currentSrc!==src && !a.paused && a.currentTime>0.1},firstHadley,{timeout:15000})
    check(hadleyRequests===2,'two distinct Hadley briefings load the voice weights once')
    await page.goto(sectionAddress)
    await page.reload()
    await page.getByText('Section exclusive',{exact:true}).waitFor({timeout:5000})
    const sectionRow=page.getByTestId('paper-read-14')
    await sectionRow.scrollIntoViewIfNeeded()
    const sectionTop=await paper.evaluate(el=>el.scrollTop)
    const originalRow=await sectionRow.elementHandle()
    await sectionRow.click()
    await page.getByTestId('reader-title').waitFor()
    check(await originalRow.evaluate(el=>el.isConnected && el.textContent.includes('Report 13')),'the selected section stays mounted behind the reader')
    check(!await page.getByTestId('reader-queue').count(),'the reader has no extra queue controls')
    await page.getByTestId('reader-close').click()
    await page.getByText('Section exclusive',{exact:true}).waitFor({timeout:3000})
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='paper-read-14',null,{timeout:3000})
    check(sectionTop>0 && Math.abs(await paper.evaluate(el=>el.scrollTop)-sectionTop)<2,'Back restores the deep section position and focus')
    check(new URL(page.url()).searchParams.get('section')==='tech_ai' && new URL(page.url()).searchParams.get('cursor')==='p2+/=','reader returns to the selected section page after reload')
    await page.getByTestId('paper-queue-14').press('Enter')
    // Start a deep item without skipping the queue between it and the selected story.
    const queuedTitles=()=>page.locator('[data-testid^="radio-next-play-"]').allTextContents()
    // Expose the retained Radio list for inspection without navigating away from Paper.
    await page.getByTestId('radio-next-all').dispatchEvent('click')
    await page.getByTestId('radio-next-16').waitFor({state:'attached',timeout:2500})
    const beforeImmediate=await queuedTitles()
    await page.getByTestId('paper-play-9').press('Enter',{timeout:2500})
    await page.waitForFunction(()=>document.querySelector('[data-testid="radio-onair-title"]')?.textContent==='Report 8' && document.querySelector('audio')?.currentTime>0.1,null,{timeout:15000})
    check(page.url()===sectionAddress && await page.getByTestId('paper-read-9').evaluate(el=>el===document.activeElement) && !await page.getByTestId('paper-play-9').count(),'Paper Play now starts the chosen story and keeps focus on its row')
    const remaining=await queuedTitles()
    check(beforeImmediate.length===17 && JSON.stringify(remaining)===JSON.stringify(beforeImmediate.filter(t=>!t.includes('Report 8'))) && await page.getByTestId('radio-heard-count').textContent()==='0','immediate playback keeps intervening rows and excludes an unheard selection from Heard')
    const playingSrc=await page.locator('audio').evaluate(a=>a.currentSrc)
    await page.getByTestId('paper-play-0').press('Enter')
    await page.waitForFunction(src=>{const a=document.querySelector('audio');return a && !a.paused && a.currentSrc!==src && a.currentTime>0.1},playingSrc)
    check(JSON.stringify(await queuedTitles())===JSON.stringify(remaining),'unqueued story preserves upcoming order')
    await page.getByTestId('section-science').click()
    await page.getByText('Stories couldn’t load.',{exact:true}).waitFor({timeout:3000})
    check(!await page.getByTestId('paper-read-0').count(),'failed section hides earlier rows')
    await page.getByTestId('paper-page').getByText('Try again',{exact:true}).click()
    await page.getByText('There are no stories here right now.',{exact:true}).waitFor({timeout:3000})
    check(!await page.getByTestId('paper-read-0').count(),'retry can distinguish empty section from failure')
    await page.getByTestId('section-front').click()
    await page.getByTestId('paper-read-14').waitFor({timeout:5000})
    const personalRequests=[]
    page.on('request',req=>{if(req.url().includes('/publications/front?'))personalRequests.push(req.url())})
    await page.getByTestId('paper-mine').click()
    await page.getByTestId('paper-choose-topics').click()
    await page.getByTestId('topic-science').click()
    await page.getByTestId('topics-done').click()
    await page.getByTestId('paper-read-0').filter({hasText:'Report 3'}).waitFor({timeout:3000})
    check(!personalRequests.length && !await page.getByTestId('paper-read-1').count(),'My edition matches secondary sections locally')
    await page.getByTestId('paper-edit-edition').click()
    await page.getByTestId('topic-science').click()
    await page.getByTestId('topic-text').fill('Chess')
    await page.getByTestId('topic-add').click()
    await page.getByTestId('topics-done').click()
    await page.getByTestId('edition-empty').waitFor()
    check(!page.url().includes('Chess') && await page.getByTestId('paper-read-14').count(),'no matches keeps the front and topic out of URL')
    await page.getByTestId('section-front').click()
    for(const reader of [false,true]){
      await page.getByTestId('section-tech_ai').click()
      await page.getByTestId('paper-older').click()
      await page.waitForFunction(()=>new URL(location.href).searchParams.get('cursor')==='p2+/=')
      await page.getByTestId('paper-read-14').scrollIntoViewIfNeeded()
      if(reader){
        await page.getByTestId('paper-read-14').click()
        await page.getByTestId('reader-title').waitFor()
      }
      const audio=await page.locator('audio').elementHandle()
      await page.getByTestId('bar-mark').click()
      if(reader) await page.getByRole('button',{name:'Autopaper',exact:true}).click()
      else await page.getByTestId('menu-paper').click()
      await page.getByTestId('appearance-menu').waitFor({state:'hidden',timeout:2500})
      const url=new URL(page.url())
      check(url.pathname===prefix+'/paper' && !url.search,'Simplex opens front from '+(reader?'reader':'section')+' '+url.pathname+url.search)
      await page.waitForFunction(()=>document.activeElement?.dataset.testid==='paper-radio',null,{timeout:2500})
      check(await paper.count()===1 && await paper.evaluate(el=>el.scrollTop===0) &&
        await audio.evaluate(a=>a===document.querySelector('audio')),'one front pane at top keeps Radio audio')
    }
    await page.getByTestId('paper-read-14').waitFor({timeout:5000})
    await page.getByTestId('paper-radio').click()
    check(new URL(page.url()).pathname===prefix+'/','reloaded front returns to radio')
    await context.close();
  }

  // Seek close to the end to exercise the real ended event. Chromium plays a real located MP3 cut.
  const { mp3, fingerprint } = JSON.parse(execFileSync('bun', [path.join(import.meta.dirname, 'shifted-fixture.ts')], {maxBuffer: 3 << 20}));
  const bytes = Buffer.from(mp3, 'base64');
  {
    const context = await browser.newContext();
    const page = await fixturePage(context);
    const bare = '/pub/texture/single';
    const story = { title: 'Single', dek: '', latest_revision: 1, route: { bare, permalink: bare + '/v1' } };
    const clip = { fingerprint: { ...fingerprint, first_frame_offset: undefined }, clip_id: 'one', story: { route: bare, version: 1, title: story.title }, show: 'Show', episode_title: 'Episode', audio_url: 'https://media.example/audio.mp3', duration_seconds: 120, start: 10, end: 40, quote: 'Quote' };
    let ranges = 0;
    const offsets = [];
    page.on('console', msg => {
      const match = msg.text().match(/offset_s=([0-9.]+) ok=true/);
      if (match) offsets.push(Number(match[1]));
    });
    await page.route('https://media.example/**', r => {
      ranges++;
      if (!r.request().headers().range) return r.abort();
      return r.fulfill({status:206, body:bytes, headers:{
      'Access-Control-Allow-Origin':'*', 'Content-Type':'audio/mpeg', 'Content-Range':'bytes 0-' + (bytes.length-1) + '/' + bytes.length,
      }});
    });
    const frontRows = [story];
    const clipRows = [clip];
    await page.route('**/api/platform/publications/front**', r => r.fulfill({ json: { stories: frontRows } }));
    let releaseClips;
    const clipGate = new Promise(resolve => { releaseClips = resolve; });
    const frontDone = page.waitForResponse('**/api/platform/publications/front**', {timeout:5000});
    await page.route('**/api/platform/podcast-clips**', async r => {
      await clipGate;
      await r.fulfill({json:{generated_at:'', clips:clipRows}});
    });
    await page.route('**/api/platform/publications/resolve*', r => r.fulfill({ json: { route: { bare: '/other', permalink: '/other/v1' }, publication: { title: 'Wrong story', kind: 'story', slug: 'other' }, version: { revision: 1 }, artifact: { render_model: [], body_doc: { schema: 'v1' } }, citations: [] } }));
    await page.goto(base + prefix + '/?app=1');
    await (await frontDone).finished();
    await page.evaluate(()=>{
      window.emptyFrames=0
      function frame(){
        if(document.querySelector('[data-testid=radio-onair-title]'))return
        if(document.querySelector('[data-testid=radio-no-overlap]')?.getClientRects().length)window.emptyFrames++
        requestAnimationFrame(frame)
      }
      frame()
    })
    await page.waitForTimeout(350);
    const launch=page.getByTestId('radio-loading')
    await launch.waitFor({timeout:3500})
    check(await launch.evaluate(el=>{
      const field=el.querySelector('[data-testid=launch-field]')
      const outer=el.getBoundingClientRect(), inner=field?.getBoundingClientRect()
      return inner && ['left','top','right','bottom'].every(k=>Math.abs(outer[k]-inner[k])<1)
        && field.querySelectorAll('[data-testid=field-strokes] svg').length===3
        && field.querySelector('[data-testid=coat-body]')!=null
    }),'the painted launch field fills the entire window with all three brush layers')
    const projection=()=>launch.locator('polygon').evaluateAll(nodes=>nodes.map(n=>n.getAttribute('points')).join('|'))
    const firstPose=await projection()
    await page.waitForFunction(before=>[...document.querySelectorAll('[data-testid="radio-loading"] polygon')].map(n=>n.getAttribute('points')).join('|')!==before,firstPose)
    check(firstPose.split('|').length===3 && await launch.getByTestId('field-contour').count()===1,'launch projects the moving three-blade Simplex on a painted field')
    for(const hidden of ['radio-axis','radio-no-overlap','radio-status'])check(!await page.getByTestId(hidden).isVisible(),hidden+' stays hidden before first selection')
    await page.emulateMedia({reducedMotion:'reduce'})
    await page.waitForTimeout(150)
    const restPose=await projection()
    await page.waitForTimeout(180)
    check(restPose===await projection() && restPose!=='','reduced motion holds the launch pose still')
    await page.emulateMedia({reducedMotion:'no-preference'})
    check(await page.getByTestId('radio-onair-title').count() === 0, 'pending catalogue cannot lock in a summary');
    await page.waitForFunction(()=>!matchMedia('(prefers-reduced-motion: reduce)').matches)
    await page.waitForTimeout(100)
    releaseClips();
    await page.getByTestId('radio-onair-title').waitFor()
    check(await launch.evaluate(el=>getComputedStyle(el).pointerEvents==='none' && el.getAttribute('aria-hidden')==='true'),'departing mark releases the ready programme immediately')
    await launch.waitFor({state:'detached',timeout:5000})
    await page.getByTestId('radio-onair-title').waitFor()
    check(await page.evaluate(()=>window.emptyFrames===0),'first selection never paints the empty message')
    await page.waitForSelector('[data-testid="radio-onair-title"]');
    check(ranges === 0, 'loading the front requests no episode bytes');
    let previousURL = '';
    for (let i = 0; i < 2; i++) {
      const previousRanges = ranges;
      await page.locator('[data-testid="radio-play"]').click();
      await page.waitForFunction(() => {
        const a = document.querySelector('audio');
        return a?.src.startsWith('blob:') && a.currentTime > 0 && !a.paused && Math.abs(a.duration - 30) < 0.2;
      }, null, {timeout: 8000});
      check(Math.abs(offsets.at(-1) - 7.3) < 0.2, 'shifted episode matched and only the 30-second cut plays');
      const nextURL = await page.locator('audio').evaluate(a => a.src);
      check(nextURL !== previousURL && ranges > previousRanges, 'each start owns a newly verified URL');
      if (i === 1) check(await page.locator('audio').evaluate(a => a.playbackRate === 1.5), 'replay keeps the selected speed');
      previousURL = nextURL;
      if (i === 0) {
        const player = page.locator('audio');
        const before = await player.getAttribute('src');
        const countBefore = ranges
        const t0 = await player.evaluate(a => {window.playingElement = a; return a.currentTime})
        for(const id of ['bar-mark','menu-settings','settings-appearance','theme-newsprint','mode-dark','close-Settings']) await page.getByTestId(id).click()
        await page.waitForFunction(t => window.playingElement.currentTime > t + 0.2, t0, {timeout: 3000})
        check(ranges === countBefore && await player.evaluate((a,url)=>a===window.playingElement && !a.paused && a.src===url, before),'theme changes preserve advancing audio, node, URL and range count')

        await page.locator('[data-testid="radio-play"]').click();
        await page.waitForFunction(() => document.querySelector('audio')?.paused, null, { timeout: 3000 });
        const transport = async id => page.locator('[data-testid="radio-' + id + '"]').click({timeout: 2000});
        const at = async seconds => page.waitForFunction(n => {
          const a = document.querySelector('audio');
          return a.paused && Math.abs(a.currentTime - n) < 0.5;
        }, seconds, {timeout: 3000});
        await transport('backward');
        await at(0);
        const originalViewport=page.viewportSize()
        for(const width of [320,390]){
          await page.setViewportSize({width,height:844})
          await page.waitForFunction(()=>document.querySelector('[data-testid="radio-transport"]').offsetHeight<=50,null,{timeout:2500})
          check(await page.getByTestId('radio-transport').evaluate(el=>el.scrollWidth<=el.clientWidth && el.querySelectorAll('button').length===5),'single transport row at '+width)
        }
        await page.setViewportSize(originalViewport)
        const scrub=page.getByTestId('radio-scrub')
        await scrub.scrollIntoViewIfNeeded()
        const rect=await scrub.boundingBox()
        await page.mouse.move(rect.x+8,rect.y+12)
        await page.mouse.down()
        await page.mouse.move(rect.x+8+rect.width/3,rect.y+12,{steps:10})
        await page.mouse.up()
        await at(10)
        check(ranges===1,'drag seeks inside the paused clip without another fetch')
        await transport('backward')
        await at(0)
        await transport('forward');
        await at(15);
        await transport('forward');
        await at(29);
        await transport('backward');
        await at(14);
        await transport('backward');
        await at(0);
        check(await player.evaluate(a => a.paused && !a.ended), 'Bounded seeks stay paused inside the verified cut');
        check(await page.getByTestId('radio-speed').getAttribute('aria-label')==='Playback speed: normal. Change speed','normal speed has a natural accessible name')
        await transport('speed');
        const slider=page.getByTestId('radio-speed-slider')
        check(await slider.evaluate(el=>getComputedStyle(el).touchAction==='pan-y'),'touch speed track allows vertical scroll')
        await slider.scrollIntoViewIfNeeded()
        const track=await slider.boundingBox()
        await page.mouse.move(track.x+track.width*.2,track.y+20)
        await page.mouse.down()
        await page.mouse.move(track.x+track.width*.6,track.y+20,{steps:10})
        await page.mouse.up()
        await page.waitForFunction(()=>document.querySelector('audio').playbackRate>1.5,null,{timeout:3000})
        await transport('speed-reset')
        await transport('speed-down')
        check(await player.evaluate(a=>a.playbackRate===0.95),'rate can step down by five hundredths')
        await transport('speed-reset')
        check(await player.evaluate(a=>a.playbackRate===1),'one tap resets the speed')
        for(let j=0;j<5;j++)await transport('speed-up')
        check((await page.getByTestId('radio-speed').getAttribute('aria-label')).includes('1.25 times'),'fractional speed names the multiplier')
        await page.waitForFunction(() => document.querySelector('audio')?.playbackRate === 1.25, null, {timeout:3000});
        check(await player.evaluate(a => a.paused) && ranges === 1, 'rate change preserves pause without refetching');
        await page.locator('[data-testid="radio-play"]').click();
        await page.waitForFunction(() => document.querySelector('audio')?.paused === false, null, { timeout: 3000 });
        check(before === await player.getAttribute('src') && ranges === 1, 'Pause and resume reuse one verified cut');
        const original = await player.elementHandle();
        await transport('forward');
        await page.waitForFunction(a => a.isConnected && !a.paused && a.currentTime >= 15 && a.currentTime < 20, original, {timeout:3000});
        const position = await original.evaluate(a => a.currentTime);
        for(let j=0;j<5;j++)await transport('speed-up')
        await transport('speed')
        await page.waitForFunction(({a, position}) => a.isConnected && !a.paused &&
          a.playbackRate === 1.5 && a.currentTime > position + 0.2 && a.currentTime < position + 5,
          {a:original, position}, {timeout:3000});
        check(await original.evaluate(a => a.src) === before && ranges === 1, 'playing seek and rate preserve the element, source and advancing sound');
        await transport('backward');
        await page.waitForFunction(a => a.isConnected && !a.paused && a.currentTime < 3, original, {timeout:3000});
        check(ranges === 1, 'Back 15 seconds seeks in place while playing');
        await original.dispose();
      }
      if (i === 1) {
        const route = '/pub/texture/later';
        frontRows.push({ ...story, title: 'Later', route: { bare: route, permalink: route + '/v1' } });
        clipRows.push({ ...clip, clip_id: 'two', story: { ...clip.story, route } });
      }
      await page.locator('audio').evaluate(a => { a.currentTime = a.duration - 0.08; });
      await page.waitForFunction(() => document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'Finished', null, {timeout:5000});
    }
    check(await page.evaluate(()=>!navigator.mediaSession.metadata && navigator.mediaSession.playbackState==='none'),'completed queue retires programme metadata')
    check(await page.locator('[data-testid="radio-heard-count"]').innerText() === '1', 'replay keeps one Heard row');
    await page.waitForSelector('[data-testid="radio-next-0"]', {timeout: 3000});
    check((await page.locator('[data-testid="radio-next-0"]').innerText()).includes('Later'), 'terminal advance discovers new supply');
    const beforeLater = ranges;
    await page.locator('[data-testid="radio-play"]').click();
    await page.waitForFunction(old => {
      const a = document.querySelector('audio');
      return a?.src.startsWith('blob:') && a.src !== old && !a.paused &&
        a.currentTime > 0 && a.currentTime < a.duration &&
        document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'On air';
    }, previousURL, {timeout: 8000});
    check(ranges > beforeLater, 'Later fetched its own verified audio');
    check(await page.locator('[data-testid="radio-onair-title"]').innerText() === 'Later', 'Play selects the newly available row');
    check(await page.locator('[data-testid="radio-heard-count"]').innerText() === '1', 'selecting the new row preserves Heard');
    await page.locator('[data-testid="radio-onair-cta"]').click();
    await page.waitForSelector('[data-testid="reader-failed"]', { timeout: 5000 });
    check(await page.locator('[data-testid="reader-title"]').count() === 0, 'mismatched story is refused');
    await page.getByTestId('close-reader').click()
    await page.getByTestId('radio-axis-next').click()
    const priorTitle=await page.getByTestId('radio-heard-play-0').getAttribute('aria-label')
    await page.getByTestId('radio-heard-play-0').click({timeout:4000})
    await page.waitForFunction(()=>document.querySelector('[data-testid="radio-onair-title"]').textContent!=='Later' && document.querySelector('audio')?.currentTime>0.05,null,{timeout:8000})
    check(priorTitle.includes(await page.getByTestId('radio-onair-title').innerText()),'Heard replays the named clip')
    check(!await page.getByRole('button',{name:priorTitle,exact:true,includeHidden:true}).count() && await page.getByTestId('radio-heard-count').innerText()==='1','Heard retires the replayed clip and records its predecessor')
    // Fail if Paper substitutes the listing summary for a queued excerpt,
    // preloads media, or loses a headline-only row during a low-queue refresh.
    frontRows.push({...story,title:'Headline only',route:{bare:'/pub/texture/short',permalink:'/pub/texture/short/v1'}})
    const beforeReload = ranges
    await page.goto(base + prefix + '/?app=1')
    await page.getByTestId('radio-onair-title').waitFor()
    check(ranges===beforeReload && await page.locator('audio').count()===0,'restoring speed does not start playback or fetch audio')
    await page.getByTestId('radio-play').click()
    await page.waitForFunction(()=>document.querySelector('audio')?.currentTime>0,null,{timeout:8000})
    check(await page.locator('audio').evaluate(a=>!a.paused && a.playbackRate===1.5),'new audio plays at the saved speed after reopening radio')
    const beforePaper=await page.locator('audio').evaluate(a=>a.currentSrc)
    const priorRanges=ranges
    await page.getByTestId('bar-mark').click()
    await page.getByTestId('menu-paper').click()
    const address=page.url()
    const excerpt=page.getByRole('button',{name:'Play excerpt now · Later',exact:true})
    await excerpt.waitFor({timeout:3000})
    check(ranges===priorRanges && await page.getByRole('button',{name:'Play headline now · Headline only',exact:true}).count()===1,'Paper names the queued excerpt and headline without fetching either')
    const retainedRead=await page.getByTestId('paper-read-1').elementHandle()
    frontRows.unshift({...story,title:'Breaking news',route:{bare:'/pub/texture/breaking',permalink:'/pub/texture/breaking/v1'}})
    await excerpt.press('Enter')
    await page.waitForFunction(src=>{
      const a=document.querySelector('audio')
      return a && a.currentSrc!==src && !a.paused && a.currentTime>0.1 && Math.abs(a.duration-30)<0.2 && document.querySelector('[data-testid="radio-onair-title"]')?.textContent==='Later'
    },beforePaper,{timeout:8000})
    await page.getByTestId('paper-queue-1').waitFor()
    check(page.url()===address && ranges===priorRanges+1 && Math.abs(offsets.at(-1)-7.3)<0.2 && await page.getByTestId('paper-queue-1').isDisabled(),'Paper starts the verified excerpt once and keeps the refreshed page')
    check(await retainedRead.evaluate(el=>el.isConnected && document.activeElement===el),'Paper focus survives immediate low-queue refresh')
    await page.waitForFunction(()=>document.querySelector('[data-testid="radio-next-play-1"]')?.textContent.includes('Breaking news'),null,{timeout:3000})
    check((await page.getByTestId('paper-read-0').innerText()).includes('Single'),'refill reaches Radio without replacing the open front')
    await page.getByTestId('paper-play-2').press('Enter')
    await page.waitForFunction(()=>document.querySelector('[data-testid="radio-onair-title"]')?.textContent==='Headline only' && document.querySelector('audio')?.currentTime>0.1,null,{timeout:15000})
    check(ranges===priorRanges+1 && await page.getByTestId('radio-heard-count').textContent()==='2','headline playback fetches no episode and Heard includes both sounding clips')
    await page.getByTestId('paper-radio').click()
    await page.getByTestId('bar-mark').click()
    await page.getByTestId('menu-paper').click()
    await page.waitForFunction(()=>document.querySelector('[data-testid="paper-read-0"]')?.textContent.includes('Breaking news'),null,{timeout:3000})
    check(true,'fresh Paper visit sees the refreshed front')
    await context.close();
  }

  // A host ignoring Range must not become the player's source.
  // Also deny voice assets for a headline-only story. The failed narration
  // must leave Retry available without recursively offering itself.
  for (const denyVoice of [false, true]) {
    const context = await browser.newContext();
    const page = await fixturePage(context);
    const bare = '/pub/texture/refusal';
    const story = { title: 'Refusal', dek: 'A local library is staying open later this evening.', latest_revision: 1, route: { bare, permalink: bare + '/v1' } };
    if (denyVoice) {
      story.dek = '';
      await page.route(base + '/mesm-tts/**', r => r.abort());
    }
    const clip = { fingerprint, clip_id: 'refusal', story: { route: bare, version: 1, title: story.title }, show: 'Show', episode_title: 'Episode', audio_url: 'https://media.example/audio.mp3', duration_seconds: 120, start: 10, end: 40, quote: 'Quote' };
    const following = {...story, title:'Following', route:{bare:bare+'-next', permalink:bare+'-next/v1'}};
    await page.route('**/api/platform/publications/front**', r => r.fulfill({ json: { stories: [story, following] } }));
    await page.route('**/api/platform/podcast-clips**', r => r.fulfill({ json: { generated_at: '', clips: [clip] } }));
    let refusedRequests = 0;
    page.on('request', req => { if (req.url().startsWith('https://media.example/')) refusedRequests++; });
    await page.route('https://media.example/**', r => r.fulfill({status:200, body:bytes, headers:{'Access-Control-Allow-Origin':'*'}}));
    await page.goto(base + prefix + '/?app=1');
    await page.locator('[data-testid="radio-play"]').click();
    await page.waitForSelector('[data-testid="radio-retry-track"]', { timeout: 5000 });
    check(await page.locator('audio').count() === 0, 'ignored Range refused without episode playback');
    if (denyVoice) {
      check(await page.getByTestId('radio-read-summary').innerText() === 'Play headline',
        'empty dek offers a headline');
      await page.getByTestId('radio-read-summary').click();
      await page.waitForFunction(() =>
        !document.querySelector('[data-testid="radio-onair-show"]') &&
        document.querySelector('[data-testid="radio-status"]')?.textContent === 'Failed',
        null, {timeout:10000});
      check(await page.getByTestId('radio-read-summary').count() === 0 &&
        await page.getByTestId('radio-retry-track').isVisible() &&
        await page.locator('audio').count() === 0 && refusedRequests === 1,
        'missing narration offers only retry without another episode request');
      await context.close();
      continue;
    }
    await page.getByTestId('radio-read-summary').click({timeout:2000});
    await page.waitForFunction(() => {
      const a = document.querySelector('audio');
      return a?.src.startsWith('blob:') && !a.paused && a.currentTime > 0.15;
    }, null, {timeout:10000});
    check(refusedRequests === 1, 'summary choice never retries the refused episode');
    check(await page.getByTestId('radio-onair-title').innerText() === story.title &&
      await page.getByTestId('radio-onair-show').count() === 0 &&
      await page.getByTestId('radio-onair-sentence').innerText() === story.dek &&
      await page.getByTestId('radio-clip-version').count() === 0,
      'summary replaces clip metadata on the same story');
    check((await page.getByTestId('radio-next-0').innerText()).includes(following.title), 'summary preserves the next story');
    await page.locator('audio').evaluate(a => { a.currentTime = a.duration - 0.1; });
    await page.waitForFunction(() => document.querySelector('[data-testid="radio-onair-title"]')?.textContent === 'Following'
      && (document.querySelector('audio')?.currentTime ?? 0) > 0.15, null, {timeout:10000});
    check(await page.getByTestId('radio-heard-count').innerText() === '1' && refusedRequests === 1,
      'one Heard row after fallback and automatic advance without another episode request');
    await context.close();
  }

  // A delayed refusal for a skipped selection must never stop or replace B.
  {
    const context = await browser.newContext({ viewport: { width: 430, height: 932 } });
    const page = await fixturePage(context);
    const bare = '/pub/texture/pending-cut';
    const story = { title: 'Pending cut', dek: '', latest_revision: 1, route: { bare, permalink: bare + '/v1' } };
    const clip = { fingerprint, clip_id: 'pending-cut', story: { route: bare, version: 1, title: story.title }, show: 'Show', episode_title: 'Episode', audio_url: 'https://media.example/audio.mp3', duration_seconds: 120, start: 10, end: 40, quote: 'Quote' };
    const next = { ...story, title: 'Next verified story', route: { bare: bare + '-b', permalink: bare + '-b/v1' } };
    const other = { ...clip, clip_id: 'next-cut', story: { ...clip.story, title: next.title, route: next.route.bare }, audio_url: 'https://media.example/b.mp3' };
    let release, done;
    const gate = new Promise(resolve => { release = resolve; });
    const settled = new Promise(resolve => { done = resolve; });
    await page.route(clip.audio_url, async r => {
      await gate;
      try { await r.fulfill({ status: 200, body: '', headers: { 'Access-Control-Allow-Origin': '*' } }); }
      catch (err) { if (!r.request().failure()) throw err; }
      finally { done(); }
    });
    await page.route(other.audio_url, r => r.fulfill({ status: 206, body: bytes, headers: {
      'Access-Control-Allow-Origin': '*', 'Content-Type': 'audio/mpeg',
      'Content-Range': 'bytes 0-' + (bytes.length - 1) + '/' + bytes.length,
    } }));
    await page.route('**/api/platform/publications/front**', r => r.fulfill({ json: { stories: [story, next] } }));
    await page.route('**/api/platform/podcast-clips**', r => r.fulfill({ json: { generated_at: '', clips: [clip, other] } }));
    await page.goto(base + prefix + '/?app=1');
    const requested = page.waitForRequest(clip.audio_url, { timeout: 5000 });
    await page.getByTestId('radio-play').click();
    await requested;
    try {
      await page.getByTestId('radio-next').click();
      await page.waitForFunction(() => document.querySelector('audio')?.currentTime > 0.1, null, {timeout:10000});
    } finally { release(); }
    await settled;
    const active = await page.locator('audio').elementHandle();
    const position = await active.evaluate(a => a.currentTime);
    await page.waitForFunction(({a,position}) => a.isConnected && !a.paused && a.currentTime > position + 0.5,
      {a:active,position}, {timeout:4000});
    check(await page.getByTestId('radio-onair-title').innerText() === next.title &&
      (await page.getByTestId('radio-status').innerText()).trim() === 'On air',
      'Next during verification keeps B playing after A cancels or refuses Range');
    await context.close();
  }

  // Pause while the selected cut is still being verified: success keeps the
  // verified cut for resume; refusal surfaces and Retry starts fresh work.
  {
    const context = await browser.newContext({ viewport: { width: 430, height: 932 } });
    const page = await fixturePage(context);
    const bare = '/pub/texture/pending-cut';
    const story = { title: 'Pending cut', dek: '', latest_revision: 1, route: { bare, permalink: bare + '/v1' } };
    const clip = { fingerprint, clip_id: 'pending-cut', story: { route: bare, version: 1, title: story.title }, show: 'Show', episode_title: 'Episode', audio_url: 'https://media.example/audio.mp3', duration_seconds: 120, start: 10, end: 40, quote: 'Quote' };
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    let held;
    const heldFirst = new Promise(resolve => { held = resolve; });
    let mediaRequests = 0;
    await page.route('https://media.example/**', async route => {
      mediaRequests++;
      if (mediaRequests === 1) {
        held();
        await gate;
      }
      return route.fulfill({ status: 206, body: bytes, headers: {
        'Access-Control-Allow-Origin': '*', 'Content-Type': 'audio/mpeg',
        'Content-Range': 'bytes 0-' + (bytes.length - 1) + '/' + bytes.length,
      } });
    });
    await page.route('**/api/platform/publications/front**', r => r.fulfill({ json: { stories: [story] } }));
    await page.route('**/api/platform/podcast-clips**', r => r.fulfill({ json: { generated_at: '', clips: [clip] } }));
    await page.goto(base + prefix + '/?app=1');
    await page.locator('[data-testid="radio-play"]').click();
    await heldFirst;
    await page.waitForFunction(() => document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'Starting', null, { timeout: 5000 });
    await page.locator('[data-testid="radio-play"]').click();
    await page.waitForFunction(() => document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'Paused', null, { timeout: 5000 });
    check(await page.locator('audio').count() === 0 && mediaRequests === 1, 'pausing a pending cut installs no player before verification');
    release();
    await page.waitForFunction(() => {
      const a = document.querySelector('audio');
      return a?.src.startsWith('blob:') && a.paused && a.currentTime === 0 &&
        document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'Paused';
    }, null, { timeout: 8000 });
    const verified = await page.locator('audio').getAttribute('src');
    await page.locator('[data-testid="radio-play"]').click();
    await page.waitForFunction(src => {
      const a = document.querySelector('audio');
      return a?.src === src && !a.paused && a.currentTime > 0.15 &&
        document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'On air';
    }, verified, { timeout: 8000 });
    check(mediaRequests === 1, 'resuming a paused pending cut reuses its verified audio');
    await context.close();
  }
  {
    const context = await browser.newContext({ viewport: { width: 430, height: 932 } });
    const page = await fixturePage(context);
    const bare = '/pub/texture/paused-refusal';
    const story = { title: 'Paused refusal', dek: '', latest_revision: 1, route: { bare, permalink: bare + '/v1' } };
    const clip = { fingerprint, clip_id: 'paused-refusal', story: { route: bare, version: 1, title: story.title }, show: 'Show', episode_title: 'Episode', audio_url: 'https://media.example/audio.mp3', duration_seconds: 120, start: 10, end: 40, quote: 'Quote' };
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    let held;
    const heldFirst = new Promise(resolve => { held = resolve; });
    let mediaRequests = 0;
    await page.route('https://media.example/**', async route => {
      mediaRequests++;
      if (mediaRequests === 1) {
        held();
        await gate;
        return route.fulfill({ status: 200, body: bytes, headers: { 'Access-Control-Allow-Origin': '*' } });
      }
      return route.fulfill({ status: 206, body: bytes, headers: {
        'Access-Control-Allow-Origin': '*', 'Content-Type': 'audio/mpeg',
        'Content-Range': 'bytes 0-' + (bytes.length - 1) + '/' + bytes.length,
      } });
    });
    await page.route('**/api/platform/publications/front**', r => r.fulfill({ json: { stories: [story] } }));
    await page.route('**/api/platform/podcast-clips**', r => r.fulfill({ json: { generated_at: '', clips: [clip] } }));
    await page.goto(base + prefix + '/?app=1');
    await page.locator('[data-testid="radio-play"]').click();
    await heldFirst;
    await page.waitForFunction(() => document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'Starting', null, { timeout: 5000 });
    await page.locator('[data-testid="radio-play"]').click();
    await page.waitForFunction(() => document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'Paused', null, { timeout: 5000 });
    release();
    await page.waitForSelector('[data-testid="radio-retry-track"]', { timeout: 5000 });
    check(await page.locator('[data-testid="radio-status"]').innerText() === 'Failed' &&
      await page.locator('[data-testid="radio-error"]').isVisible() &&
      await page.locator('audio').count() === 0 && mediaRequests === 1,
      'a refused cut while paused reports Failed instead of sticking Paused');
    await page.getByTestId('radio-play').click();
    await page.waitForFunction(() => {
      const a = document.querySelector('audio');
      return a?.src.startsWith('blob:') && !a.paused && a.currentTime > 0.15 &&
        document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'On air';
    }, null, { timeout: 8000 });
    check(mediaRequests === 2, 'Play after a paused cut failure requests fresh verified audio');
    await context.close();
  }
  if (staticRoot) {
    const mesmRoot = path.resolve(process.env.MESM_ROOT);
    const context = await browser.newContext({ viewport: { width: 430, height: 932 } });
    const page = await fixturePage(context);
    const story = { title: 'Paused narration', dek: 'A local library is staying open later this evening.', latest_revision: 1, route: { bare: '/pub/texture/paused-narration', permalink: '/pub/texture/paused-narration/v1' } };
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    let held;
    const heldFirst = new Promise(resolve => { held = resolve; });
    let attempts = 0;
    await page.route(base + '/mesm-tts/v3/models/v3.pdn', async route => {
      attempts++;
      if (attempts === 1) {
        held();
        await gate;
        return route.abort();
      }
      return route.fulfill({ path: path.resolve(mesmRoot, 'v3/models/v3.pdn'), contentType: 'application/octet-stream' });
    });
    await page.route('**/api/platform/publications/front**', r => r.fulfill({ json: { stories: [story] } }));
    await page.route('**/api/platform/podcast-clips**', r => r.fulfill({ status: 503, body: 'Unavailable' }));
    await page.goto(base + prefix + '/?app=1');
    await page.waitForSelector('[data-testid="radio-onair-title"]', { timeout: 5000 });
    await page.locator('[data-testid="radio-play"]').click();
    await heldFirst;
    await page.waitForFunction(() => document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'Starting', null, { timeout: 5000 });
    await page.locator('[data-testid="radio-play"]').click();
    await page.waitForFunction(() => document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'Paused', null, { timeout: 5000 });
    check(await page.locator('audio').count() === 0, 'pausing pending narration installs no player');
    release();
    await page.waitForSelector('[data-testid="radio-retry-track"]', { timeout: 10000 });
    check(await page.locator('[data-testid="radio-status"]').innerText() === 'Failed' &&
      await page.locator('[data-testid="radio-error"]').isVisible() &&
      await page.getByTestId('radio-read-summary').count() === 0 && attempts === 1,
      'a refused narration while paused reports Failed without offering itself again');
    await page.getByTestId('radio-retry-track').click();
    await page.waitForFunction(() => {
      const a = document.querySelector('audio');
      return a?.src.startsWith('blob:') && !a.paused && a.currentTime > 0.15 &&
        document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'On air';
    }, null, { timeout: 15000 });
    check(attempts === 2, 'Retry after a paused narration failure loads the voice and plays');
    await context.close();
  }

  // More than a sample page, including a repeated front row.
  {
    const context = await browser.newContext({ viewport: { width: 430, height: 932 } });
    const page = await fixturePage(context);
    const stories = Array.from({ length: 10 }, (_, i) => {
      const bare = '/pub/texture/sample-' + i;
      return { title: 'Sample ' + i, dek: '', latest_revision: 1, route: { bare, permalink: bare + '/v1' } };
    });
    const clips = stories.map(({ route, title }, i) => ({
      fingerprint: { ...fingerprint, bitrate_kbps: undefined }, clip_id: 'cut-' + i, story: { route: route.bare, version: 1, title },
      show: 'Show', episode_title: 'Episode', audio_url: 'https://media.example/audio.mp3',
      duration_seconds: 120, start: 10, end: 40, quote: 'Sample quote.',
    }));
    let reads = 0;
    await page.route('**/api/platform/publications/front**', r => {
      reads++;
      return r.fulfill({ json: { stories: [stories[0], ...stories] } });
    });
    await page.route('**/api/platform/podcast-clips**', r => r.fulfill({ json: { generated_at: '2026-12-27T20:09:00Z', clips } }));
    await page.route('https://media.example/**', r => r.abort());
    await page.goto(base + prefix + '/?app=1', { waitUntil: 'domcontentloaded' });
    await page.getByTestId('radio-next-6').waitFor({timeout:15000})
    const all=page.getByTestId('radio-next-all')
    check(await page.getByTestId('radio-next-7').count()===0 && (await all.innerText()).includes('9'),'seven rows initially, all nine queued')
    await all.press('Enter')
    await page.getByTestId('radio-next-8').waitFor({timeout:2500})
    await all.press('Enter')
    check(await page.getByTestId('radio-next-7').count()===0 && await all.evaluate(el=>el===document.activeElement),'Fewer restores seven rows and keeps keyboard focus')
    await all.click()
    check((await page.locator('[data-testid="radio-up-next"]').innerText()).includes(' · 9'), 'ten distinct tracks leave nine upcoming');
    check((await page.locator('[data-testid="radio-next-8"]').innerText()).includes('Sample 9'), 'last match remains in front order');
    const queued=()=>page.locator('[data-testid^="radio-next-"]').evaluateAll(rows=>rows.filter(row=>/^radio-next-\d+$/.test(row.dataset.testid)).map(row=>row.textContent.match(/Sample \d+|Fresh report/)?.[0]))
    await page.setViewportSize({width:430,height:1300})
    await dragQueue(page,1,5)
    check((await queued()).join('|')===[1,3,4,5,6,2,7,8,9].map(n=>'Sample '+n).join('|'),'grip moves directly down to an arbitrary middle position')
    await dragQueue(page,5,1)
    await dragQueue(page,8,0)
    check((await queued()).join('|')===[9,1,2,3,4,5,6,7,8].map(n=>'Sample '+n).join('|'),'Play next moves only the selected story')
    check(await page.getByTestId('radio-onair-title').innerText()==='Sample 0' && await page.getByTestId('radio-heard-count').innerText()==='0' && reads===1,'Play next leaves the current selection, history and feed alone')
    const bare = '/pub/texture/new';
    stories.push({ ...stories[0], title: 'Fresh report', route: { bare, permalink: bare + '/v1' } });
    clips.unshift({ ...clips[0], clip_id: 'replacement' });
    clips.push({ ...clips[0], clip_id: 'fresh', story: { route: bare, title: 'Fresh report', version: 1 } });
    const next = page.locator('[data-testid="radio-next"]');
    await next.click()
    check(await page.getByTestId('radio-onair-title').innerText()==='Sample 9','Next consumes the promoted story')
    await next.click()
    await next.click()
    await page.getByText('Fresh report', { exact: true }).first().waitFor({ timeout: 5000 });
    check((await page.locator('[data-testid="radio-up-next"]').innerText()).includes(' · 7'), 'refresh appends only unseen stories');
    check((await page.locator('[data-testid="radio-next-6"]').innerText()).includes('Fresh report'), 'refresh preserves upcoming order');
    await next.click();
    await page.waitForTimeout(500);
    check(reads === 3, 'each low-queue advance refreshes once, including unchanged results');
    await page.getByTestId('radio-next-remove-0').click({timeout:2500})
    clips.find(c=>c.clip_id==='cut-4').clip_id='new-cut-4'
    await next.click()
    await page.waitForFunction(()=>document.querySelector('[data-testid="radio-onair-title"]')?.textContent==='Sample 5',null,{timeout:3000})
    await page.getByTestId('radio-next-remove-3').press('Enter',{timeout:2500})
    check(await page.getByTestId('radio-next-play-2').evaluate(el=>el===document.activeElement),'removing the tail focuses its predecessor')
    for(let i=0;i<3;i++) await page.getByTestId('radio-next-remove-0').press('Enter',{timeout:2500})
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='radio-browse-paper',null,{timeout:2500})
    check(await page.getByTestId('radio-browse-paper').evaluate(el=>el===document.activeElement) && await page.getByTestId('radio-up-next').innerText()==='UP NEXT','empty queue hands focus to Browse Paper')
    await next.click()
    await page.waitForFunction(()=>document.querySelector('[data-testid="radio-browse-paper"]'),null,{timeout:3000})
    await page.waitForTimeout(500)
    check(reads===5 && (await queued()).length===0,'refills respect removed routes after clip replacement and exhaustion')
    const browse=page.getByTestId('radio-browse-paper')
    const searchStory=async()=>{
      await page.getByTestId('bar-mark').click()
      await page.getByTestId('launcher-search').fill('Sample 1')
      await page.getByTestId('launcher-hit').first().press('Enter')
      await page.getByTestId('frame-reader').waitFor()
    }
    await page.setViewportSize({width:1440,height:900})
    await searchStory()
    await page.getByTestId('raise-home').click({position:{x:8,y:8}})
    await browse.press('Enter')
    await page.getByTestId('frame-paper').waitFor()
    check(await page.getByTestId('frame-reader').count()===1,'opening first desktop Paper retains standalone Reader')
    await page.getByTestId('close-paper').press('Enter')
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='move-home')
    await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))))
    check(await page.evaluate(()=>document.activeElement?.dataset.testid==='move-home' && !!document.querySelector('[data-testid=close-reader]')?.closest('[inert]')),'closing Paper returns focus to the previously raised Radio, not the route behind it')
    await page.getByTestId('raise-reader').press('Enter')
    await page.waitForFunction(()=>document.activeElement?.dataset.testid==='move-reader')
    await page.getByTestId('close-reader').press('Enter')
    await page.setViewportSize({width:430,height:932})
    await page.evaluate(()=>{
      const observer=new MutationObserver(()=>{
        const button=document.querySelector('[data-testid="paper-queue-4"]')
        if(!button)return
        window.paperReady=!button.closest('[inert]')
        observer.disconnect()
      })
      observer.observe(document.body,{subtree:true,childList:true})
      document.addEventListener('keydown',event=>{if(event.key==='Enter')window.paperKey=event.target.dataset.testid},true)
    })
    await browse.click()
    await page.keyboard.press('Enter')
    check(await page.evaluate(()=>window.paperKey!=='radio-browse-paper'),'raw Enter cannot reactivate hidden Browse Paper')
    if(new URL(page.url()).pathname.endsWith('/'))await browse.click()
    await page.setViewportSize({width:1440,height:900})
    await page.getByTestId('raise-home').click({position:{x:8,y:8}})
    await browse.press('Enter')
    await page.waitForFunction(()=>document.activeElement?.closest('[data-testid=frame-paper]'))
    check(await page.getByTestId('frame-paper').count()===1,'Browse raises an existing Paper window once')
    await page.getByTestId('bar-mark').click()
    await page.getByTestId('menu-podcasts').click()
    await page.getByTestId('appearance-menu').waitFor({state:'detached'})
    await searchStory()
    await page.getByTestId('raise-home').click({position:{x:8,y:8}})
    await browse.press('Enter')
    await page.waitForFunction(()=>document.activeElement?.closest('[data-testid=frame-paper]'))
    check(await page.getByTestId('frame-reader').count()===1 && await page.getByTestId('frame-paper').count()===1,'desktop Browse preserves Reader behind the existing Paper')
    await page.getByTestId('raise-home').click({position:{x:8,y:8}})
    await page.setViewportSize({width:430,height:932})
    await browse.click()
    await page.waitForURL('**/paper')
    await page.getByTestId('paper-queue-4').press('Enter',{timeout:3000})
    await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve()))))
    check(await page.evaluate(()=>document.activeElement?.dataset.testid==='paper-read-4'),'queue focus wins on re-entry after Reader')
    await page.getByTestId('paper-radio').click()
    check(await page.evaluate(()=>window.paperReady && window.paperKey==='paper-queue-4'),'Browse Paper activates the queue on its first mounted frame')
    check((await queued()).join('|')==='Sample 4','Paper explicitly restores a removed story once')
    await context.close();
  }

  // 2. Stale response after Next/Back: hold the first resolve, return to radio, Next, then release it.
  if (!staticRoot) {
    const context = await browser.newContext({ viewport: { width: 430, height: 932 } });
    const page = await fixturePage(context);
    let heldRoute = null;
    let release;
    const gate = new Promise((resolve) => { release = resolve; });
    let firstResolve = true;
    await page.route('**/api/platform/publications/resolve*', async (route) => {
      if (firstResolve) {
        firstResolve = false;
        heldRoute = new URL(route.request().url()).searchParams.get('route') || '';
        await gate;
      }
      try { await route.continue(); } catch { /* the browser may have cancelled it */ }
    });
    await page.goto(base + prefix + '/?app=1', { waitUntil: 'domcontentloaded' });
    await page.waitForSelector('[data-testid="radio-onair-title"]', { timeout: 20000 });
    const titleA = await page.locator('[data-testid="radio-onair-title"]').innerText();
    const clipA = await page.getByTestId('radio-onair-title').getAttribute('id');
    await page.locator('[data-testid="radio-play"]').click();
    await page.waitForFunction(() => document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'On air', null, { timeout: 15000 });
    await page.locator('[data-testid="radio-onair-cta"]').click();
    await page.waitForSelector('[data-testid="reader-loading"]', { timeout: 10000 });
    check(heldRoute && heldRoute.length > 0, 'stale: first resolve request is held');
    check(await page.locator('[data-testid="reader-title"]').count() === 0, 'stale: no stale title while first resolve is pending');
    await page.locator('[data-testid="reader-close"]').click();
    await page.waitForTimeout(450);
    await page.locator('[data-testid="radio-next"]').click();
    await page.waitForFunction((old) => document.querySelector('[data-testid="radio-onair-title"]')?.textContent?.trim() !== old, titleA, { timeout: 15000 });
    await page.waitForTimeout(500);
    const titleB = await page.locator('[data-testid="radio-onair-title"]').innerText();
    const clipB = await page.getByTestId('radio-onair-title').getAttribute('id');
    release();
    await page.waitForTimeout(1200);
    check(await page.locator('[data-testid="radio-onair-title"]').innerText() === titleB, 'stale: late A response does not replace current B');
    check(await page.getByTestId('radio-onair-title').getAttribute('id') === clipB, 'stale: late A response does not replace B version label');
    check(await page.locator('[data-testid="reader-page"]').count() === 0, 'stale: late A response does not reopen the reader');
    check(await page.evaluate(() => { const a = document.querySelector('audio'); return a && !a.paused; }), 'stale: playback of B continues');
    await page.locator('[data-testid="radio-onair-cta"]').click();
    await page.waitForSelector('[data-testid="reader-title"]', { timeout: 20000 });
    await page.waitForTimeout(500);
    check(await page.locator('[data-testid="reader-title"]').innerText() === titleB, 'stale: opening B resolves and shows B only');
    check(await page.locator('[data-testid="reader-failed"]').count() === 0, 'stale: B resolved identity matches requested B');
    console.log('stale: A clip label', clipA, 'B clip label', clipB);
    await context.close();
  }

  // 3. Older clip version vs newer front/resolved article: version identities stay separate and the newer article is explicit.
  {
    const context = await browser.newContext({ viewport: { width: 430, height: 932 } });
    const page = await fixturePage(context);
    const route = '/pub/texture/fixture-version';
    const frontFixture = { stories: [{ title: 'Fixture story', dek: 'Fixture dek', latest_revision: 4, route: { bare: route, permalink: `${route}/v4` } }] };
    const clipFixture = { generated_at: '2026-12-27T20:09:00Z', clips: [{
      clip_id: 'clip-fixture-old-version',
      story: { route, version: 3, title: 'Fixture story' },
      show: 'Fixture Show', episode_title: 'Fixture episode',
      fingerprint, audio_url: 'https://media.example/fixture.mp3', duration_seconds: 60, start: 5, end: 20,
      quote: 'Fixture quote for the version regression.',
    }] };
    const resolvedFixture = {
      route: { path: route, state: 'active', bare: route, permalink: `${route}/v4` },
      transclusions:[{source_entity_id:'proof',access_policy:{visibility:'public',route:'public'},snapshot_text:'Full public evidence'}],
      publication: { id: 'pub-fixture', title: 'Fixture story '+ 'W'.repeat(64), slug: 'fixture-version', state: 'published', kind: 'story' },
      nav: {revision:4,prev:2,next:0,latest:4},
      version: { id: 'pub-fixture-v4', revision: 4, content_hash: 'a', source_revision_hash: 'b', projection_hash: 'c', manifest_hash: 'd', published_at: '2026-12-27T20:00:00Z' },
      artifact: {
        manifest_id: 'artman-fixture', media_type: 'text/plain; charset=utf-8', content: '# Fixture story',
        body_doc: { schema: 'choir.texture_doc.v1' },
        render_model: [{ id: 'block-1', kind: 'heading', text: '# Fixture story', start: 0, end: 15, span_id: 'obj:choir.retrieval_span:fixture', text_hash: 'sha256:fixture' }, {id:'body',kind:'paragraph',text:'A longer sentence wraps naturally in the narrow reader. [2] '+ 'W'.repeat(64),start:16,end:71,span_id:'body',text_hash:'fixture'}],
      },
      references: [
        { kind: 'cited', target_kind: 'external', title: 'later.example', excerpt: 'A second report. Details follow.', url: 'https://later.example/report', citation_numbers: [4] },
        { kind: 'cited', target_kind: 'story', title: 'Earlier coverage', excerpt: 'An earlier dispatch.', route:'/pub/texture/earlier', url:'https://choir.news/pub/texture/earlier', citation_numbers:[5] },
        { kind: 'cited', target_kind: 'story', title: 'Internal', citation_numbers: [1] },
        { kind: 'cited', target_kind: 'external', id:'proof', title: 'Source report', excerpt: 'The measured gain was 175 ms. '+ 'W'.repeat(64), citation_numbers: [2,3], url: 'https://news.example/report', host: 'wrong.example' },
        { kind: 'cited', target_kind: 'external', title: 'Unsafe', url: 'javascript:alert(1)' },
      ],
      citations: [],
    };
    const earlierResolved = {
      route: { path: '/pub/texture/earlier', state: 'active', bare: '/pub/texture/earlier', permalink: '/pub/texture/earlier/v1' },
      publication: { id: 'pub-earlier', title: 'Earlier coverage', slug: 'earlier', state: 'published', kind: 'story' },
      nav: { revision: 1, prev: 0, next: 0, latest: 1 },
      version: { id: 'pub-earlier-v1', revision: 1, content_hash: 'e1', source_revision_hash: 'e2', projection_hash: 'e3', manifest_hash: 'e4', published_at: '2026-12-26T12:00:00Z' },
      artifact: {
        manifest_id: 'artman-earlier', media_type: 'text/plain; charset=utf-8', content: 'An earlier dispatch body.',
        body_doc: { schema: 'choir.texture_doc.v1' },
        render_model: [{ id: 'earlier-body', kind: 'paragraph', text: 'An earlier dispatch body.', start: 0, end: 25, span_id: 's-e', text_hash: 'h-e' }],
      },
      references: [],
      citations: [],
    };
    await page.route('**/api/platform/publications/front**', (r) => r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(frontFixture) }));
    await page.route('**/api/platform/podcast-clips**', (r) => r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(clipFixture) }));
    await page.route('**/api/platform/publications/resolve**', (r) => {
      const reqRoute = new URL(r.request().url()).searchParams.get('route') || '';
      const payload = reqRoute.startsWith('/pub/texture/earlier') ? earlierResolved : resolvedFixture;
      return r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(payload) });
    });
    await page.goto(base + prefix + '/?app=1', { waitUntil: 'domcontentloaded' });
    await page.waitForSelector('[data-testid="radio-onair-title"]', { timeout: 15000 });
    check((await page.getByTestId('radio-onair-title').getAttribute('id')).endsWith('track-3-4'), 'version: clip v3 and front v4 stay separate on home');
    await page.locator('[data-testid="radio-onair-cta"]').click();
    await page.waitForSelector('[data-testid="reader-title"]', { timeout: 15000 });
    check(await page.locator('[data-testid="reader-newer"]').count() === 1, 'version: newer-than-clip note is explicit');
    check(await page.getByTestId('reader-newer').innerText() === 'This story has been updated since the clip aired.', 'version: plain update notice');
    await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{window.publicLink=text}}}))
    await page.getByTestId('reader-menu').click()
    await page.getByTestId('reader-menu-share').click()
    await page.getByTestId('reader-share-sheet').waitFor()
    await page.getByTestId('reader-copy-link').click()
    check(await page.evaluate(()=>window.publicLink==='https://choir.news/pub/texture/fixture-version/v4'),'Copy link pins the resolved revision')
    await page.getByTestId('reader-versions').click()
    await page.getByTestId('reader-versions-sheet').waitFor()
    check(await page.getByTestId('reader-step-2').count()===1 && await page.getByTestId('reader-step-3').count()===0,'previous version skips the missing revision')
    await page.getByTestId('reader-versions-close').click()

    check(await page.locator('[data-testid="reader-failed"]').count() === 0, 'version: resolved route identity matches');
    if (staticRoot) {
      check(new URL(page.url()).pathname === route, 'reader uses clean root /pub/texture URL without /exact3');
      await page.reload()
      await page.getByTestId('reader-title').waitFor({timeout:5000})
      check(await page.getByTestId('reader-title').isVisible(), 'direct reader reload resolves in the clean shell')
    }
    check(!await page.getByTestId('reader-reset').count(),'no text-size controls')
    for (const choice of ['signal','newsprint','rothko']) {
      const family = JSON.parse(fs.readFileSync(new URL('../AutoradioLab/themes/'+choice+'.json',import.meta.url))).type.read
      for (const id of ['bar-mark', 'menu-settings', 'settings-appearance', 'theme-'+choice, 'menu-close']) await page.getByTestId(id).click()
      check(await page.getByTestId('reader-title').evaluate((el,expected)=>{
        const css=document.createElement('span').style
        css.fontFamily=expected
        return !!css.fontFamily && getComputedStyle(el).fontFamily===css.fontFamily
      },choice==='signal'?"ui-serif, 'Iowan Old Style', Charter, Georgia, serif":family),choice+' uses its serif reading family')
    }
    for (const width of [320,390]) {
      await page.setViewportSize({width,height:800})
      for (const id of ['reader-title','reader-block-body','reader-reference-0']) {
        const fits=await page.getByTestId(id).evaluate(el=>{
          const card=el.closest('[data-testid="reader-window"]').getBoundingClientRect()
          const walker=document.createTreeWalker(el,NodeFilter.SHOW_TEXT)
          while(walker.nextNode()) {
            const node=walker.currentNode
            if(!node.data.includes('W'.repeat(64))) continue
            const range=document.createRange()
            range.selectNodeContents(node)
            const lines=[...range.getClientRects()]
            return lines.length>1 && lines.every(r=>r.left>=card.left && r.right<=card.right && r.right<=innerWidth)
          }
          return false
        })
        check(fits,id+' wraps unbroken text within the card on '+width+'px')
      }
    }

    const cite=page.getByTestId('reader-cite-body-1')
    const citeStyle=await cite.evaluate(el=>{
      const cs=getComputedStyle(el)
      return {text:el.textContent,verticalAlign:cs.verticalAlign,lineHeight:cs.lineHeight,whiteSpace:cs.whiteSpace,role:el.getAttribute('role')}
    })
    check(citeStyle.text==='2' && citeStyle.verticalAlign==='super' && citeStyle.lineHeight==='0px' && citeStyle.whiteSpace==='nowrap' && citeStyle.role==='button',
      'inline citation is a bracketless non-wrapping superscript button: ' + JSON.stringify(citeStyle))
    // Sweep narrow widths so the sentence wraps right across the citation boundary and prove it never detaches onto a new line.
    for(const w of [316,320,328,336,348,360,376,390]){
      await page.setViewportSize({width:w,height:800})
      const attached=await page.getByTestId('reader-block-body').evaluate(block=>{
        const citeEl=block.querySelector('[data-testid="reader-cite-body-1"]')
        if(!citeEl)return false
        const prevText=citeEl.previousSibling?.textContent||''
        const prevNode=citeEl.previousSibling
        const r=document.createRange()
        // Last visible non-glue character before the citation (the period in "reader.")
        let idx=prevText.length-1
        while(idx>0 && prevText[idx]==='\u2060')idx--
        r.setStart(prevNode.nodeType===3?prevNode:prevNode.firstChild,idx)
        r.setEnd(prevNode.nodeType===3?prevNode:prevNode.firstChild,idx+1)
        const charRect=r.getBoundingClientRect()
        const citeRect=citeEl.getBoundingClientRect()
        return citeRect.width>0 && citeRect.left>=charRect.right-1 && Math.abs(citeRect.bottom-charRect.bottom)<charRect.height && citeRect.top<charRect.top+4
      })
      check(attached,'inline citation stays glued to its word without line-wrapping at '+w+'px')
    }
    await page.setViewportSize({width:390,height:800})
    await cite.click()
    const expanded=page.getByTestId('reader-field-expanded')
    await expanded.getByTestId('field-contour').waitFor()
    check(await expanded.evaluate(el=>getComputedStyle(el).backgroundColor==='rgba(0, 0, 0, 0)'),'expanded source has only painted edges')
    check(await expanded.getByTestId('source-paint').getByTestId('coat-body').first().evaluate(path=>{
      const pigment=getComputedStyle(path).getPropertyValue('--field-body').trim()
      const probe=document.createElement('span')
      probe.style.color=pigment
      document.body.append(probe)
      const expected=getComputedStyle(probe).color
      probe.remove()
      return !!probe.style.color && expected===getComputedStyle(path).fill
    }),'expanded citation SVG uses its measured pigment')
    check(await expanded.getByTestId('source-paint').evaluate(el=>{
      const opacities=role=>[...el.querySelectorAll(`[data-testid="coat-${role}"]`)].map(p=>Number(getComputedStyle(p.parentElement).opacity))
      const under=opacities('undercoat'), halo=opacities('halo'), body=opacities('body')
      return under.length>0 && under.every(a=>a>0 && a<1) &&
        halo.length>0 && halo.every(a=>a>0 && a<1) &&
        body.length>=2 && body.slice(0,-1).every(a=>a>0 && a<1) && body.at(-1)===1 &&
        new Set([...under,...halo,...body]).size>=4
    }),'expanded citation preserves distinct per-coat translucency across undercoat, halo, body rim and solid body')
    await page.getByText('Full public evidence',{exact:true}).waitFor({timeout:3000})
    await cite.click()
    check(!await page.getByText('Full public evidence',{exact:true}).count(),'citation expands and folds in place')
    const source = page.getByTestId('reader-reference-0');
    const laterText = await page.getByTestId('reader-reference-1').innerText();
    check((await source.innerText()).includes('The measured gain was 175 ms.') && laterText.split('A second report.').length === 2 && laterText.includes('Details follow.'), 'source context preserves excerpts and uses a host-only headline once');
    await source.waitFor({timeout:3000});
    check(await source.getAttribute('href') === 'https://news.example/report' &&
      await source.getAttribute('target') === '_blank' && (await source.innerText()).toLowerCase().includes('news.example') &&
      (await source.innerText()).includes('Source report') && (await source.innerText()).includes('2, 3') &&
      (await page.getByTestId('reader-reference-1').innerText()).includes('4 ·') &&
      await page.getByTestId('reader-reference-3').count() === 0,
      'reader exposes a cited HTTPS link with the destination host and rejects unsafe links');
    const own = page.getByTestId('reader-related-2');
    const ownText = await own.innerText();
    check(['5 · CITED STORY','Earlier coverage','An earlier dispatch.'].every(t => ownText.includes(t)),
      'cited Autopaper story renders as an in-app unified story row in citation order');
    await context.route('https://news.example/report', r => r.fulfill({contentType:'text/html',body:'<title>Source report</title>'}));
    const opened = context.waitForEvent('page', {timeout:5000});
    await source.click();
    const tab = await opened;
    await tab.waitForLoadState('domcontentloaded');
    check(tab.url() === 'https://news.example/report' && await tab.evaluate(() => window.opener === null && document.referrer === '') &&
      await page.getByTestId('reader-title').isVisible(), 'source opens in an isolated tab and leaves the article in place');
    await tab.close();
    let unexpectedPopups = 0;
    context.on('page', () => { unexpectedPopups++; });
    await own.click();
    await page.getByTestId('reader-title').filter({ hasText: 'Earlier coverage' }).waitFor({ timeout: 5000 });
    check(unexpectedPopups === 0 && (await page.getByTestId('reader-title').innerText()).trim() === 'Earlier coverage',
      'cited Autopaper story navigates in-app without opening a popup tab');
    await context.close();
  }

  // 4. Story Viewer Exact 2 parity (GzhelAxis + horizontal swipe + keyboard prev/next + Related Stories) & justified news typography.
  {
    const context = await browser.newContext({ viewport: { width: 390, height: 844 } });
    const page = await fixturePage(context);
    const stories = [
      {
        title: 'Harbour bridge reconstruction enters final steel span assembly phase',
        dek: 'Engineers complete the north tower anchorage ahead of winter tides.',
        section: 'infrastructure',
        entities: [{ id: 'e-harbour', label: 'Harbour Bridge' }],
        latest_revision: 2,
        route: { bare: '/pub/texture/harbour-span', permalink: '/pub/texture/harbour-span/v2' },
      },
      {
        title: 'Commuter ferry schedule expands during Harbour Bridge lane closures',
        dek: 'Extra electric vessels add morning departures across the bay.',
        section: 'infrastructure',
        entities: [{ id: 'e-harbour', label: 'Harbour Bridge' }],
        latest_revision: 3,
        route: { bare: '/pub/texture/harbour-ferry', permalink: '/pub/texture/harbour-ferry/v3' },
      },
      {
        title: 'Port freight terminal deploys automated battery cranes along pier four',
        dek: 'Shore power upgrades cut docked vessel emissions across the waterfront.',
        section: 'infrastructure',
        latest_revision: 1,
        route: { bare: '/pub/texture/port-cranes', permalink: '/pub/texture/port-cranes/v1' },
      },
    ];
    const frontFixture = { sections: [{ id: 'infrastructure', label: 'Infrastructure' }], stories };
    const clipFixture = { generated_at: '2026-12-30T00:00:00Z', clips: [] };
    await page.route('**/api/platform/publications/front**', (r) => r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(frontFixture) }));
    await page.route('**/api/platform/podcast-clips**', (r) => r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(clipFixture) }));
    await page.route('**/api/platform/publications/resolve**', (r) => {
      const reqRoute = new URL(r.request().url()).searchParams.get('route') || '';
      const s = stories.find((x) => reqRoute === x.route.bare || reqRoute === x.route.permalink) || stories[0];
      return r.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          route: { path: s.route.bare, state: 'active', bare: s.route.bare, permalink: s.route.permalink },
          publication: { id: 'pub-' + s.route.bare, title: s.title, slug: s.route.bare.split('/').pop(), state: 'published', kind: 'story' },
          version: { id: 'ver-' + s.latest_revision, revision: s.latest_revision, content_hash: 'a', source_revision_hash: 'b', projection_hash: 'c', manifest_hash: 'd', published_at: '2026-12-30T10:00:00Z' },
          artifact: {
            manifest_id: 'm1', media_type: 'text/plain; charset=utf-8', content: s.dek,
            body_doc: { schema: 'choir.texture_doc.v1' },
            render_model: [
              { id: 'p1', kind: 'paragraph', text: 'Crews worked overnight to weld the main box girders into position while inspectors verified cable tension across the western approach.', start: 0, end: 131, span_id: 's1', text_hash: 'h1' },
              { id: 'q1', kind: 'quote', text: 'Every span measurement landed within two millimetres of design tolerances.', start: 132, end: 205, span_id: 's2', text_hash: 'h2' },
            ],
          },
          references: [],
          citations: [],
        }),
      });
    });

    await page.goto(base + prefix + '/paper', { waitUntil: 'domcontentloaded' });
    await page.getByTestId('paper-read-0').waitFor({ timeout: 10000 });
    const paperJustify = await page.getByTestId('story-layout-0').evaluate((el) => {
      const texts = [...el.children].map((c) => getComputedStyle(c).textAlign);
      return texts.length >= 2 && texts.every((a) => a === 'justify');
    });
    check(paperJustify, 'Autopaper headline and dek use justified news alignment');

    await page.getByTestId('paper-read-0').click();
    await page.getByTestId('reader-title').waitFor({ timeout: 10000 });
    const readerAlign = await page.evaluate(() => {
      const align = (tid) => {
        const el = document.querySelector(`[data-testid="${tid}"]`);
        return el ? getComputedStyle(el).textAlign : '';
      };
      return {
        title: align('reader-title'),
        dekCount: document.querySelectorAll('[data-testid="reader-dek"]').length,
        body: align('reader-block-p1'),
        quote: align('reader-block-q1'),
      };
    });
    check(readerAlign.title === 'left' && readerAlign.dekCount === 0 && readerAlign.body === 'justify' && readerAlign.quote === 'justify',
      'Story Viewer headline stands alone left-aligned while article body and quote stay justified: ' + JSON.stringify(readerAlign));
    const headerAligned = await page.evaluate(() => {
      const mid = (tid) => {
        const r = document.querySelector(`[data-testid="${tid}"]`)?.getBoundingClientRect();
        return r ? r.top + r.height / 2 : -1;
      };
      const l = mid('reader-listen'), m = mid('reader-menu'), c = mid('reader-close');
      return l > 0 && m > 0 && c > 0 && Math.abs(l - c) <= 2 && Math.abs(m - c) <= 2;
    });
    check(headerAligned, 'Story Viewer mobile close button aligns horizontally with Listen and ... menu buttons');
    check(await page.getByTestId('reader-section').innerText() === 'INFRASTRUCTURE' || (await page.getByTestId('reader-section').innerText()).toLowerCase() === 'infrastructure',
      'Story Viewer displays section eyebrow');
    check(await page.getByTestId('reader-axis').isVisible() && await page.getByTestId('reader-axis-prev').isDisabled() && !(await page.getByTestId('reader-axis-next').isDisabled()),
      'Story Viewer GzhelAxis shows disabled prev at start and active next');

    // Horizontal swipe left advances from story 0 -> story 1.
    const box = await page.getByTestId('reader-page').boundingBox();
    await page.mouse.move(box.x + box.width * 0.8, box.y + box.height * 0.5);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width * 0.15, box.y + box.height * 0.5, { steps: 10 });
    await page.mouse.up();
    await page.waitForFunction(() => document.querySelector('[data-testid="reader-title"]')?.textContent?.includes('Commuter ferry'), null, { timeout: 5000 });
    check(true, 'horizontal swipe left advances to next story');

    // Horizontal swipe right returns from story 1 -> story 0.
    await page.mouse.move(box.x + box.width * 0.2, box.y + box.height * 0.5);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width * 0.85, box.y + box.height * 0.5, { steps: 10 });
    await page.mouse.up();
    await page.waitForFunction(() => document.querySelector('[data-testid="reader-title"]')?.textContent?.includes('Harbour bridge'), null, { timeout: 5000 });
    check(true, 'horizontal swipe right moves to previous story');

    // Keyboard ArrowRight advances and ArrowLeft returns.
    await page.keyboard.press('ArrowRight');
    await page.waitForFunction(() => document.querySelector('[data-testid="reader-title"]')?.textContent?.includes('Commuter ferry'), null, { timeout: 5000 });
    await page.keyboard.press('ArrowLeft');
    await page.waitForFunction(() => document.querySelector('[data-testid="reader-title"]')?.textContent?.includes('Harbour bridge'), null, { timeout: 5000 });
    check(true, 'keyboard ArrowRight/ArrowLeft navigate between adjacent stories');

    // Unified "Sources & related stories" renders at bottom (excluding current story) and tapping opens that story.
    await page.getByTestId('reader-sources').waitFor({ timeout: 5000 });
    const relText = await page.getByTestId('reader-related-0').innerText();
    check(relText.includes('Commuter ferry') && !relText.includes('Harbour bridge reconstruction'),
      'Related stories lists topically related stories at bottom and excludes current story');
    await page.getByTestId('reader-related-0').click();
    await page.waitForFunction(() => document.querySelector('[data-testid="reader-title"]')?.textContent?.includes('Commuter ferry'), null, { timeout: 5000 });
    check(true, 'tapping a related story opens it in the Story Viewer');
    await context.close();
  }

  // 5. Wave 8: Full Exact 2 Story Viewer parity (Header Listen + ..., Version/Date + Versions sheet, Story Action Sheet + In-App Share Sheet, Hear It clips, AI disclosure, Unified Sources & related stories with 6-row toggle).
  {
    const context = await browser.newContext({ viewport: { width: 390, height: 844 } });
    const page = await fixturePage(context);
    const bare = '/pub/texture/wave8-story';
    const frontStories = [
      {
        title: 'Wave 8 main report',
        dek: 'Clean summary of the wave eight story.',
        section: '',
        entities: [{ id: 'e1', label: 'Grid' }],
        latest_revision: 4,
        route: { bare, permalink: `${bare}/v4` },
      },
      {
        title: 'Wave 8 related one',
        dek: 'First related grid report.',
        section: 'energy',
        entities: [{ id: 'e1', label: 'Grid' }],
        latest_revision: 2,
        route: { bare: '/pub/texture/wave8-rel-1', permalink: '/pub/texture/wave8-rel-1/v2' },
      },
      {
        title: 'Wave 8 related two',
        dek: 'Second related grid report.',
        section: 'energy',
        entities: [{ id: 'e1', label: 'Grid' }],
        latest_revision: 1,
        route: { bare: '/pub/texture/wave8-rel-2', permalink: '/pub/texture/wave8-rel-2/v1' },
      },
      {
        title: 'Wave 8 related three',
        dek: 'Third related grid report.',
        section: 'energy',
        entities: [{ id: 'e1', label: 'Grid' }],
        latest_revision: 1,
        route: { bare: '/pub/texture/wave8-rel-3', permalink: '/pub/texture/wave8-rel-3/v1' },
      },
    ];
    const wave8Clips = [
      {
        clip_id: 'w8-clip-1',
        story: { route: bare, version: 4, title: 'Wave 8 main report' },
        show: 'Grid Weekly',
        episode_title: 'Storage Deep Dive',
        feed_url: 'https://feeds.example/grid.xml',
        episode_guid: 'ep-grid-42',
        audio_url: 'https://media.example/grid42.mp3',
        duration_seconds: 1800,
        start: 10,
        end: 88,
        quote: '“Battery storage cut evening peaks in half.”',
        fingerprint,
      },
      {
        clip_id: 'w8-clip-2',
        story: { route: bare, version: 4, title: 'Wave 8 main report' },
        show: 'Power Hour',
        episode_title: 'Transmission Notes',
        feed_url: 'https://feeds.example/power.xml',
        episode_guid: 'ep-power-7',
        audio_url: 'https://media.example/power7.mp3',
        duration_seconds: 900,
        start: 30,
        end: 75,
        quote: 'New lines connect coastal wind.',
        fingerprint,
      },
    ];
    let resolveCount = 0;
    await page.route('**/api/platform/publications/front**', (r) => r.fulfill({ json: { sections: [{ id: 'energy', label: 'Energy' }], stories: frontStories } }));
    await page.route('**/api/platform/podcast-clips**', (r) => r.fulfill({ json: { generated_at: '2026-12-30T00:00:00Z', clips: wave8Clips } }));
    await page.route('https://feeds.example/grid.xml', (r) => r.fulfill({
      contentType: 'application/xml',
      body: `<rss version="2.0"><channel><title>Grid Weekly</title><item><guid>ep-grid-42</guid><title>Storage Deep Dive</title><enclosure url="https://media.example/grid42.mp3" type="audio/mpeg" length="12345"/></item></channel></rss>`,
    }));
    await page.route('**/api/platform/publications/resolve**', (r) => {
      resolveCount++;
      const reqRoute = new URL(r.request().url()).searchParams.get('route') || '';
      const rev = reqRoute.endsWith('/v2') ? 2 : 4;
      const isMain = reqRoute.startsWith(bare);
      return r.fulfill({
        json: {
          route: { path: isMain ? bare : reqRoute, state: 'active', bare: isMain ? bare : reqRoute, permalink: isMain ? `${bare}/v${rev}` : `${reqRoute}/v1` },
          publication: { id: 'pub-w8', title: isMain ? (rev === 2 ? 'Wave 8 main report (v2)' : 'Wave 8 main report') : 'Wave 8 related', slug: 'wave8-story', state: 'published', kind: 'story' },
          version: { id: `v-${rev}`, revision: rev, content_hash: 'a', source_revision_hash: 'b', projection_hash: 'c', manifest_hash: 'd', published_at: '2026-12-30T14:00:00Z' },
          nav: isMain ? { revision: rev, prev: rev === 4 ? 2 : 0, next: rev === 2 ? 4 : 0, latest: 4 } : { revision: 1, prev: 0, next: 0, latest: 1 },
          artifact: {
            manifest_id: 'm-w8', media_type: 'text/plain', content: 'Wave 8 full story content for copy check.',
            body_doc: { schema: 'choir.texture_doc.v1' },
            render_model: Array.from({ length: 12 }, (_, i) => ({
              id: `w8-p-${i}`, kind: 'paragraph',
              text: `Paragraph ${i + 1} explains how grid-scale storage shifted winter load balancing across regional substations.`,
              start: i * 100, end: (i + 1) * 100, span_id: `s-${i}`, text_hash: `h-${i}`,
            })),
          },
          references: isMain ? [
            { kind: 'cited', target_kind: 'external', title: 'Federal Register', excerpt: 'Official rule.', url: 'https://in.gov.br/rule-1', citation_numbers: [1] },
            { kind: 'cited', target_kind: 'external', title: 'Agency Report', excerpt: 'Data summary.', url: 'https://agenciabrasil.ebc.com.br/rep-2', citation_numbers: [2] },
            { kind: 'cited', target_kind: 'external', title: 'Energy Bulletin', excerpt: 'Grid update.', url: 'https://energy.example/b3', citation_numbers: [3] },
            { kind: 'cited', target_kind: 'external', title: 'Climate Desk', excerpt: 'Seasonal outlook.', url: 'https://climate.example/c4', citation_numbers: [4] },
            { kind: 'cited', target_kind: 'external', title: 'Fifth Source Outside Initial Six', excerpt: 'Revealed on expand.', url: 'https://fifth.example/f5', citation_numbers: [5] },
          ] : [],
          citations: [],
        },
      });
    });

    await page.addInitScript(() => {
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async (t) => { window.w8Copied = t; } } });
      Object.defineProperty(navigator, 'share', { configurable: true, value: async (d) => { window.w8Shared = d; } });
    });

    await page.goto(base + prefix + '/read?page=' + encodeURIComponent(`${bare}/v2`), { waitUntil: 'domcontentloaded' });
    await page.getByTestId('reader-title').filter({ hasText: 'Wave 8 main report (v2)' }).waitFor({ timeout: 10000 });

    // 1. Default AUTOPAPER kicker + Listen + ... menu on mobile AND desktop.
    check((await page.getByTestId('reader-section').innerText()).trim().toUpperCase() === 'AUTOPAPER', 'Wave 8: default AUTOPAPER kicker appears when story has no section');
    check(await page.getByTestId('reader-listen').isVisible() && await page.getByTestId('reader-menu').isVisible(), 'Wave 8: Listen and ... menu visible in mobile article header');
    await page.setViewportSize({ width: 1280, height: 800 });
    check(await page.getByTestId('reader-section').isVisible() && await page.getByTestId('reader-listen').isVisible() && await page.getByTestId('reader-menu').isVisible(), 'Wave 8: header kicker, Listen and ... menu visible on desktop too');
    await page.setViewportSize({ width: 390, height: 844 });

    // 2. Version & Date row + Versions sheet (ordered latest-first, no fabricated v3).
    const verLine = await page.getByTestId('reader-versions').innerText();
    check(verLine.includes('Version 2 of 4') && verLine.includes('Dec 30, 2026'), 'Wave 8: version & date line in heading: ' + verLine);
    await page.getByTestId('reader-versions').click();
    await page.getByTestId('reader-versions-sheet').waitFor();
    const versionOrder = await page.locator('[data-testid="reader-versions-sheet"] [data-testid^="reader-version-"]').evaluateAll((els) => els.map((e) => e.dataset.testid).filter((t) => /^reader-version-\d+$/.test(t)));
    check(JSON.stringify(versionOrder) === JSON.stringify(['reader-version-4', 'reader-version-2']), 'Wave 8: Versions sheet lists verified revisions latest-first without fabricating v3: ' + JSON.stringify(versionOrder));
    check(await page.getByTestId('reader-version-current').innerText() === 'Viewing', 'Wave 8: current revision marked Viewing');
    await page.getByTestId('reader-step-4').click();
    await page.getByTestId('reader-title').filter({ hasText: /^Wave 8 main report$/ }).waitFor();

    // 3. Story Action Sheet (...) + In-App Share Sheet (Copy link + Copy content + Share...).
    await page.getByTestId('reader-menu').click();
    await page.getByTestId('reader-menu-sheet').waitFor();
    for (const tid of ['reader-menu-play', 'reader-menu-queue', 'reader-menu-versions', 'reader-menu-sources', 'reader-menu-ask', 'reader-menu-share', 'reader-menu-copy-link', 'reader-menu-web', 'reader-menu-reload']) {
      check(await page.getByTestId(tid).isVisible(), 'Wave 8: menu sheet shows ' + tid);
    }
    check(await page.getByTestId('reader-menu-web').getAttribute('href') === `https://choir.news${bare}/v4`, 'Wave 8: Open on the web links to pinned revision');

    // Direct Copy link button in the ... sheet copies the pinned revision URL and closes the sheet.
    await page.getByTestId('reader-menu-copy-link').click();
    await page.getByTestId('reader-menu-sheet').waitFor({ state: 'detached' });
    check(await page.evaluate((want) => window.w8Copied === want, `https://choir.news${bare}/v4`), 'Wave 8: menu sheet Copy link copies pinned revision URL');
    await page.getByTestId('reader-menu').click();
    await page.getByTestId('reader-menu-sheet').waitFor();

    // Share ALWAYS opens our in-app share sheet (never jumps straight to OS share) with Copy link + Copy content + Share...
    await page.getByTestId('reader-menu-share').click();
    await page.getByTestId('reader-share-sheet').waitFor();
    check(await page.evaluate(() => !window.w8Shared), 'Wave 8: Share opens in-app share sheet before calling navigator.share');
    check(await page.getByTestId('reader-copy-link').innerText() === 'Copy link' && await page.getByTestId('reader-copy-text').innerText() === 'Copy content' && await page.getByTestId('reader-share-system').isVisible(), 'Wave 8: in-app share sheet exposes Copy link, Copy content and Share…');
    await page.getByTestId('reader-copy-text').click();
    check(await page.evaluate(() => window.w8Copied === 'Wave 8 full story content for copy check.'), 'Wave 8: Copy content copies article text');

    // Menu -> Sources scrolls down toward Sources & related stories.
    await page.getByTestId('reader-page').evaluate((el) => { el.scrollTop = 0; });
    await page.getByTestId('reader-menu').click();
    await page.getByTestId('reader-menu-sources').click();
    await page.waitForFunction(() => (document.querySelector('[data-testid="reader-page"]')?.scrollTop ?? 0) > 100, null, { timeout: 3000 });
    check(true, 'Wave 8: Sources menu action scrolls reader to Sources & related stories');

    // Menu -> Reload triggers a fresh resolve request.
    const beforeReloadCount = resolveCount;
    await page.getByTestId('reader-menu').evaluate((e) => e.click());
    await page.getByTestId('reader-menu-reload').click();
    const reloadDeadline = Date.now() + 3000;
    while (resolveCount <= beforeReloadCount && Date.now() < reloadDeadline) await page.waitForTimeout(25);
    check(resolveCount > beforeReloadCount, 'Wave 8: Reload re-fetches story resolution');

    // Menu -> Ask about this document opens Ask panel.
    await page.getByTestId('reader-menu').evaluate((e) => e.click());
    await page.getByTestId('reader-menu-ask').click();
    await page.getByTestId('ask-panel').waitFor({ timeout: 3000 });
    check(true, 'Wave 8: Ask about this document opens Ask panel');
    await page.getByTestId('ask-close').click();

    // 5. Hear It section renders matching clips with Play / Queue / Open episode.
    await page.getByTestId('reader-hear-it').waitFor();
    const clipCardText = await page.getByTestId('clip-w8-clip-1').innerText();
    check(clipCardText.includes('Battery storage cut evening peaks in half.') && clipCardText.includes('Grid Weekly · Storage Deep Dive · 1:18'), 'Wave 8: Hear it clip card renders cleaned quote and Show · Episode · m:ss attribution');
    await page.getByTestId('clip-queue-w8-clip-2').click();
    check((await page.getByTestId('radio-next-0').innerText()).includes('Wave 8 main report'), 'Wave 8: Hear it Queue inserts clip into Up next');

    // 6. AI disclosure + Unified Sources & related stories (balanced 6-row preview + Show all / Show fewer toggle).
    check((await page.getByTestId('reader-disclosure').innerText()).includes('Written by AI.'), 'Wave 8: AI disclosure renders above sources');
    const sourcesEl = page.getByTestId('reader-sources');
    check((await sourcesEl.innerText()).includes('Sources & related stories'), 'Wave 8: unified Sources & related stories heading');
    check((await page.getByTestId('reader-reference-0').innerText()).includes('1 · SOURCE · IN.GOV.BR'), 'Wave 8: external source uses N · SOURCE · HOST eyebrow');
    check(await page.getByTestId('reader-reference-3').count() === 1 && await page.getByTestId('reader-related-4').count() === 1 && await page.getByTestId('reader-related-5').count() === 1, 'Wave 8: collapsed 6 rows balance 4 cited sources + 2 related stories');
    check(await page.getByTestId('reader-reference-6').count() === 0, 'Wave 8: 7th row hidden while collapsed');
    const toggleBtn = page.getByTestId('reader-refs-toggle');
    check((await toggleBtn.innerText()).includes('Show all 8 sources & related stories'), 'Wave 8: toggle advertises full unified count');
    await toggleBtn.click();
    check(await page.getByTestId('reader-reference-6').isVisible() && await page.getByTestId('reader-related-7').isVisible() && (await toggleBtn.innerText()) === 'Show fewer', 'Wave 8: toggle reveals all 8 rows and flips to Show fewer');
    await toggleBtn.click();
    check(await page.getByTestId('reader-reference-6').count() === 0, 'Wave 8: Show fewer collapses back to 6 rows');

    // 5b. Hear It "Open episode" opens Shows on that show & episode.
    await page.getByTestId('clip-open-w8-clip-1').click();
    await page.getByTestId('shows-page').waitFor({ timeout: 5000 });
    await page.getByTestId('play-episode').waitFor({ timeout: 5000 });
    check((await page.getByTestId('shows-page').innerText()).includes('Storage Deep Dive'), 'Wave 8: Hear it Open episode navigates to Shows on the matching episode');
    await context.close();
  }

  // 6. Paper 100-story iOS Safari GPU memory regression: progressive windowing, single-SVG contours, no per-coat opacity SVGs, bounded 3x DPR backing store, anchor restore and scope resets.
  {
    const context = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 3 });
    const page = await fixturePage(context);
    const makeBatch = (prefixName, count, section) => Array.from({ length: count }, (_, i) => ({
      title: `${prefixName} dispatch number ${i + 1}`,
      dek: `Detailed morning report covering infrastructure and research updates for story ${i + 1}.`,
      section: section || (i % 2 === 0 ? 'science' : 'infrastructure'),
      latest_revision: 1,
      route: { bare: `/pub/texture/${prefixName.toLowerCase()}-${i}`, permalink: `/pub/texture/${prefixName.toLowerCase()}-${i}/v1` },
    }));
    const hundred = makeBatch('Front', 100, '');
    const sciencePage1 = makeBatch('Science1', 50, 'science');
    const sciencePage2 = makeBatch('Science2', 50, 'science');
    const allHundred = [...hundred, ...sciencePage1, ...sciencePage2];
    await page.route('**/api/platform/publications/front**', (r) => {
      const u = new URL(r.request().url());
      const section = u.searchParams.get('section') || '';
      const cursor = u.searchParams.get('cursor') || '';
      if (section === 'science' && cursor === 'sci-p2') {
        return r.fulfill({ json: { stories: sciencePage2 } });
      }
      if (section === 'science') {
        return r.fulfill({ json: { stories: sciencePage1, next_cursor: 'sci-p2' } });
      }
      return r.fulfill({
        json: { sections: [{ id: 'science', label: 'Science' }, { id: 'infrastructure', label: 'Infrastructure' }], stories: hundred },
      });
    });
    await page.route('**/api/platform/podcast-clips**', (r) => r.fulfill({ json: { generated_at: '2026-12-30T00:00:00Z', clips: [] } }));
    await page.route('**/api/platform/publications/resolve**', (r) => {
      const reqRoute = new URL(r.request().url()).searchParams.get('route') || '';
      const s = allHundred.find((x) => reqRoute === x.route.bare || reqRoute === x.route.permalink) || hundred[0];
      return r.fulfill({
        json: {
          route: { path: s.route.bare, state: 'active', bare: s.route.bare, permalink: s.route.permalink },
          publication: { id: 'pub-' + s.route.bare, title: s.title, slug: s.route.bare.split('/').pop(), state: 'published', kind: 'story' },
          version: { id: 'ver-1', revision: 1, content_hash: 'a', source_revision_hash: 'b', projection_hash: 'c', manifest_hash: 'd', published_at: '2026-12-30T10:00:00Z' },
          artifact: {
            manifest_id: 'm1', media_type: 'text/plain; charset=utf-8', content: s.dek,
            body_doc: { schema: 'choir.texture_doc.v1' },
            render_model: [{ id: 'p1', kind: 'paragraph', text: s.dek, start: 0, end: s.dek.length, span_id: 's1', text_hash: 'h1' }],
          },
          references: [], citations: [],
        },
      });
    });
    await page.goto(base + prefix + '/paper', { waitUntil: 'domcontentloaded' });
    await page.getByTestId('paper-read-19').waitFor({ timeout: 10000 });
    await page.getByTestId('paper-field-0').getByTestId('field-contour').waitFor({ timeout: 10000 });
    check(await page.getByTestId('paper-read-20').count() === 0, '100-story Paper mounts 20 stories initially');
    check(await page.getByTestId('paper-more').isVisible(), '100-story Paper shows More stories button');

    const metrics = await page.evaluate(() => {
      const svgs = [...document.querySelectorAll('svg')];
      const activeSvgs = svgs.filter((svg) => !svg.closest('[inert]'));
      const contourChildSvgs = document.querySelectorAll('[data-testid="field-contour"] svg').length;
      const contourOpacityLayers = [...document.querySelectorAll('[data-testid="field-contour"] svg')].filter((el) => Number(getComputedStyle(el).opacity) < 1).length;
      let areaPx = 0;
      for (const svg of svgs) {
        const r = svg.getBoundingClientRect();
        if (r.width > 0 && r.height > 0) areaPx += r.width * r.height;
      }
      const mb3x = (areaPx * 9 * 4) / (1024 * 1024);
      const leadStrokes = document.querySelectorAll('[data-testid="paper-field-0"] [data-testid="field-strokes"] svg').length;
      const rowStrokes = document.querySelectorAll('[data-testid="paper-field-1"] [data-testid="field-strokes"] svg').length;
      return { activeSvgCount: activeSvgs.length, totalSvgCount: svgs.length, contourChildSvgs, contourOpacityLayers, mb3x: Number(mb3x.toFixed(1)), leadStrokes, rowStrokes };
    });
    console.log('paper-100 metrics (3x DPR):', JSON.stringify(metrics));
    check(metrics.activeSvgCount <= 60, `100-story Paper keeps active SVG count <= 60 (got ${metrics.activeSvgCount}, total DOM ${metrics.totalSvgCount})`);
    check(metrics.contourChildSvgs === 0 && metrics.contourOpacityLayers === 0, `field-contour has zero child opacity SVGs (got ${metrics.contourChildSvgs}/${metrics.contourOpacityLayers})`);
    check(metrics.mb3x < 250, `100-story Paper keeps 3x DPR SVG backing store < 250 MB (got ${metrics.mb3x} MB)`);
    check(metrics.leadStrokes === 3 && metrics.rowStrokes === 0, `lead keeps 3 brush strokes while repeated paper-row omits them (got lead=${metrics.leadStrokes}, row=${metrics.rowStrokes})`);

    // Expand to 40, open story #35, return to Paper -> anchor #35 restores focus cleanly.
    await page.getByTestId('paper-more').click();
    await page.getByTestId('paper-read-39').waitFor({ timeout: 5000 });
    check(await page.getByTestId('paper-read-40').count() === 0, 'clicking More stories expands Paper from 20 to 40 stories');
    await page.getByTestId('paper-read-35').scrollIntoViewIfNeeded();
    await page.getByTestId('paper-read-35').click();
    await page.getByTestId('reader-title').filter({ hasText: 'Front dispatch number 36' }).waitFor({ timeout: 5000 });
    await page.getByTestId('reader-close').click();
    await page.waitForFunction(() => document.activeElement?.dataset.testid === 'paper-read-35', null, { timeout: 3000 });
    check(true, 'returning from Reader to expanded Paper restores focus on anchored story #35');

    // Switching section clears stale paperOrigin and resets to 20 mounted cards.
    await page.getByTestId('paper-page').evaluate((el) => { el.scrollTop = 0; });
    await page.getByTestId('section-science').click();
    await page.getByTestId('paper-read-0').filter({ hasText: 'Science1 dispatch number 1' }).waitFor({ timeout: 5000 });
    await page.getByTestId('paper-read-19').waitFor({ timeout: 5000 });
    check(await page.getByTestId('paper-read-20').count() === 0 && await page.getByTestId('paper-more').isVisible(),
      'switching section clears stale anchor and resets Paper window to 20 stories');

    // Expand science page 1 all the way to reveal Older stories, click Older stories -> page 2 resets to 20 cards.
    await page.getByTestId('paper-more').click();
    await page.getByTestId('paper-read-39').waitFor({ timeout: 5000 });
    await page.getByTestId('paper-more').click();
    await page.getByTestId('paper-read-49').waitFor({ timeout: 5000 });
    await page.getByTestId('paper-older').waitFor({ timeout: 5000 });
    await page.getByTestId('paper-older').click();
    await page.getByTestId('paper-read-0').filter({ hasText: 'Science2 dispatch number 1' }).waitFor({ timeout: 5000 });
    await page.getByTestId('paper-read-19').waitFor({ timeout: 5000 });
    check(await page.getByTestId('paper-read-20').count() === 0 && await page.getByTestId('paper-more').isVisible(),
      'clicking Older stories resets next cursor page to 20 mounted stories');

    // Expand Paper, leave to Radio, and re-enter fresh Paper -> resets to 20 stories (no stale paperLimit/paperOrigin).
    await page.getByTestId('paper-more').click();
    await page.getByTestId('paper-read-39').waitFor({ timeout: 5000 });
    await page.getByTestId('paper-page').evaluate((el) => { el.scrollTop = 0; });
    await page.getByTestId('paper-radio').click();
    await page.getByTestId('radio-onair-title').waitFor({ timeout: 5000 });
    await page.getByTestId('bar-mark').click();
    await page.getByTestId('menu-paper').click();
    await page.getByTestId('paper-read-19').waitFor({ timeout: 5000 });
    check(await page.getByTestId('paper-read-20').count() === 0 && await page.getByTestId('paper-more').isVisible(),
      'leaving expanded Paper to Radio and re-entering fresh Paper resets window to 20 stories');
    await context.close();
  }
  // Story LRU cache, adjacent next-story prefetch, and explicit menu reload.
  {
    const context = await browser.newContext({ viewport: { width: 390, height: 844 } });
    const page = await fixturePage(context);
    const cacheStories = [
      { title: 'Cache story alpha', dek: 'First cached story', latest_revision: 1, route: { bare: '/pub/texture/cache-alpha', permalink: '/pub/texture/cache-alpha/v1' } },
      { title: 'Cache story beta', dek: 'Second cached story', latest_revision: 1, route: { bare: '/pub/texture/cache-beta', permalink: '/pub/texture/cache-beta/v1' } },
    ];
    const resolveHits = [];
    let alphaVersion = 0;
    await page.route('**/api/platform/publications/front**', (r) =>
      r.fulfill({ json: { stories: cacheStories } }),
    );
    await page.route('**/api/platform/podcast-clips**', (r) =>
      r.fulfill({ json: { generated_at: '2026-12-30T00:00:00Z', clips: [] } }),
    );
    await page.route('**/api/platform/publications/resolve**', (r) => {
      const reqRoute = new URL(r.request().url()).searchParams.get('route') || '';
      resolveHits.push(reqRoute);
      const s = cacheStories.find((x) => x.route.permalink === reqRoute || x.route.bare === reqRoute);
      if (!s) return r.fulfill({ status: 404, json: {} });
      const isAlpha = s === cacheStories[0];
      const gen = isAlpha ? ++alphaVersion : 1;
      const bodyText = isAlpha ? `Alpha body generation ${gen}.` : 'Beta prefetched body.';
      return r.fulfill({
        status: 200,
        headers: { 'cache-control': 'public, max-age=60' },
        json: {
          route: { path: s.route.bare, state: 'active', bare: s.route.bare, permalink: s.route.permalink },
          publication: { id: 'pub-' + s.route.bare, title: s.title, slug: s.route.bare.split('/').pop(), state: 'published', kind: 'story' },
          version: { id: 'ver-1', revision: 1, content_hash: 'a', source_revision_hash: 'b', projection_hash: 'c', manifest_hash: 'd', published_at: '2026-12-30T10:00:00Z' },
          artifact: {
            manifest_id: 'm1', media_type: 'text/plain; charset=utf-8', content: bodyText,
            body_doc: { schema: 'choir.texture_doc.v1' },
            render_model: [{ id: 'p1', kind: 'paragraph', text: bodyText, start: 0, end: bodyText.length, span_id: 's1', text_hash: 'h1' }],
          },
          references: [], citations: [],
        },
      });
    });
    await page.goto(base + prefix + '/paper', { waitUntil: 'domcontentloaded' });
    await page.getByTestId('paper-read-1').waitFor({ timeout: 5000 });
    const prefetchedBeta = page.waitForResponse(
      (res) => res.url().includes('/api/platform/publications/resolve') && new URL(res.url()).searchParams.get('route') === cacheStories[1].route.permalink && res.status() === 200,
      { timeout: 5000 },
    );
    await page.getByTestId('paper-read-0').click();
    await page.getByTestId('reader-title').filter({ hasText: 'Cache story alpha' }).waitFor({ timeout: 5000 });
    await page.getByTestId('reader-page').getByText('Alpha body generation 1.').waitFor({ timeout: 5000 });
    await prefetchedBeta;
    check(resolveHits.length === 2, `opening cacheable story prefetches adjacent next story (hits=${resolveHits.length})`);

    // Clicking next opens prefetched beta with 0 additional network requests.
    const hitsBeforeNext = resolveHits.length;
    await page.getByTestId('reader-axis-next').click();
    await page.getByTestId('reader-title').filter({ hasText: 'Cache story beta' }).waitFor({ timeout: 5000 });
    await page.getByTestId('reader-page').getByText('Beta prefetched body.').waitFor({ timeout: 5000 });
    await page.waitForTimeout(150);
    check(resolveHits.length === hitsBeforeNext, `reader-axis-next uses prefetched cache with 0 extra fetches (delta=${resolveHits.length - hitsBeforeNext})`);

    // Reopening prev (alpha) uses LRU cache with 0 additional network requests.
    const hitsBeforePrev = resolveHits.length;
    await page.getByTestId('reader-axis-prev').click();
    await page.getByTestId('reader-title').filter({ hasText: 'Cache story alpha' }).waitFor({ timeout: 5000 });
    await page.getByTestId('reader-page').getByText('Alpha body generation 1.').waitFor({ timeout: 5000 });
    await page.waitForTimeout(150);
    check(resolveHits.length === hitsBeforePrev, `reader-axis-prev uses LRU cache with 0 extra fetches (delta=${resolveHits.length - hitsBeforePrev})`);

    // Clicking reader-menu-reload bypasses cache and fetches fresh content.
    const hitsBeforeReload = resolveHits.length;
    await page.getByTestId('reader-menu').click();
    await page.getByTestId('reader-menu-reload').click();
    await page.getByTestId('reader-page').getByText('Alpha body generation 2.').waitFor({ timeout: 5000 });
    check(resolveHits.length === hitsBeforeReload + 1, `reader-menu-reload triggers 1 fresh network request (delta=${resolveHits.length - hitsBeforeReload})`);
    await context.close();
  }
  // Full-article sentence-streaming speech: plays multiple streaming chunks of a resolved article
  // before advancing to the next story, instead of stopping after a 1-paragraph dek.
  {
    const context = await browser.newContext({ viewport: { width: 390, height: 844 } });
    const page = await fixturePage(context);
    const streamStories = [
      { title: 'Streamed Full Article', dek: 'One-line preview dek.', latest_revision: 1, route: { bare: '/pub/texture/stream-full', permalink: '/pub/texture/stream-full/v1' } },
      { title: 'Next Streamed Story', dek: 'Short follow-up summary.', latest_revision: 1, route: { bare: '/pub/texture/stream-next', permalink: '/pub/texture/stream-next/v1' } },
    ];
    const fullArticleMarkdown = [
      '# Streamed Full Article',
      '',
      'Utilities added fourteen gigawatts of new grid storage across coastal substations this quarter [1]. Engineers completed interconnection trials two weeks ahead of the spring forecast.',
      '',
      'Regional grid operators reported that evening wholesale spikes dropped noticeably after the largest installations came online. Additional battery sites are scheduled to join the network before summer.',
    ].join('\n');
    await page.route('**/api/platform/publications/front**', (r) =>
      r.fulfill({ json: { stories: streamStories } }),
    );
    await page.route('**/api/platform/podcast-clips**', (r) =>
      r.fulfill({ json: { generated_at: '2026-12-30T00:00:00Z', clips: [] } }),
    );
    await page.route('**/api/platform/publications/resolve**', (r) => {
      const reqRoute = new URL(r.request().url()).searchParams.get('route') || '';
      const s = streamStories.find((x) => x.route.permalink === reqRoute || x.route.bare === reqRoute);
      if (!s) return r.fulfill({ status: 404, json: {} });
      const content = s === streamStories[0] ? fullArticleMarkdown : '# ' + s.title;
      return r.fulfill({
        status: 200,
        headers: { 'cache-control': 'public, max-age=300' },
        json: {
          route: { path: s.route.bare, state: 'active', bare: s.route.bare, permalink: s.route.permalink },
          publication: { id: 'pub-' + s.route.bare, title: s.title, slug: s.route.bare.split('/').pop(), state: 'published', kind: 'story' },
          version: { id: 'ver-1', revision: 1, content_hash: 'a', source_revision_hash: 'b', projection_hash: 'c', manifest_hash: 'd', published_at: '2026-12-30T10:00:00Z' },
          artifact: {
            manifest_id: 'm1', media_type: 'text/plain; charset=utf-8', content,
            body_doc: { schema: 'choir.texture_doc.v1' },
            render_model: [{ id: 'p1', kind: 'heading', text: '# ' + s.title, start: 0, end: s.title.length + 2, span_id: 's1', text_hash: 'h1' }],
          },
          references: [], citations: [],
        },
      });
    });
    await page.goto(base + prefix + '/?app=1', { waitUntil: 'domcontentloaded' });
    await page.getByTestId('radio-onair-title').filter({ hasText: 'Streamed Full Article' }).waitFor({ timeout: 5000 });
    await page.getByTestId('radio-play').click();
    await page.waitForFunction(() => (document.querySelector('audio')?.currentTime ?? 0) > 0.1, null, { timeout: 15000 });
    const seenChunkSrcs = [];
    const firstSrc = await page.locator('audio').evaluate((a) => a.src);
    seenChunkSrcs.push(firstSrc);

    // End chunk 0: MUST transition to chunk 1 of the SAME full article (not advance to Next Streamed Story).
    await page.locator('audio').evaluate((a) => { a.currentTime = Math.max(0, a.duration - 0.08); });
    await page.waitForFunction((prevSrc) => {
      const a = document.querySelector('audio');
      return a && a.src && a.src.startsWith('blob:') && a.src !== prevSrc && a.currentTime > 0.05;
    }, firstSrc, { timeout: 15000 });
    const secondSrc = await page.locator('audio').evaluate((a) => a.src);
    const titleAfterChunk0 = await page.getByTestId('radio-onair-title').innerText();
    const heardAfterChunk0 = await page.getByTestId('radio-heard-count').innerText();
    check(
      titleAfterChunk0 === 'Streamed Full Article' && heardAfterChunk0 === '0' && secondSrc !== firstSrc,
      `multi-paragraph article streams chunk 1 without prematurely advancing (title=${titleAfterChunk0}, heard=${heardAfterChunk0})`,
    );
    seenChunkSrcs.push(secondSrc);

    // Finish remaining chunks of Story 0 and verify it advances to Story 1 only after the final chunk.
    let prev = secondSrc;
    for (let step = 0; step < 8; step++) {
      const curTitle = await page.getByTestId('radio-onair-title').innerText();
      if (curTitle === 'Next Streamed Story') break;
      await page.locator('audio').evaluate((a) => { if (Number.isFinite(a.duration) && a.duration > 0.1) a.currentTime = Math.max(0, a.duration - 0.08); });
      await page.waitForFunction((lastSrc) => {
        const title = document.querySelector('[data-testid="radio-onair-title"]')?.textContent;
        const a = document.querySelector('audio');
        if (title === 'Next Streamed Story') return (a?.currentTime ?? 0) > 0.05;
        return a && a.src && a.src.startsWith('blob:') && a.src !== lastSrc && a.currentTime > 0.05;
      }, prev, { timeout: 15000 });
      const nextTitle = await page.getByTestId('radio-onair-title').innerText();
      const nextSrc = await page.locator('audio').evaluate((a) => a.src);
      if (nextTitle === 'Streamed Full Article' && !seenChunkSrcs.includes(nextSrc)) {
        seenChunkSrcs.push(nextSrc);
      }
      prev = nextSrc;
    }
    const finalTitle = await page.getByTestId('radio-onair-title').innerText();
    const finalHeard = await page.getByTestId('radio-heard-count').innerText();
    check(
      finalTitle === 'Next Streamed Story' && finalHeard === '1' && seenChunkSrcs.length >= 2,
      `full article streamed ${seenChunkSrcs.length} chunks and then advanced cleanly to Next Streamed Story`,
    );
    await context.close();
  }
} finally {
  await browser.close();
}
console.log(staticRoot ? 'offline fixtures: PASS (live stale-response test excluded)' : 'regressions: PASS');
