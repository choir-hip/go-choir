// Run with node against a local static bake served at the origin root.
// Fail on a silent runner refusal even when the DOM still shows the previous frame.
import {createRequire} from 'node:module';
import assert from 'node:assert/strict';
const require = createRequire(new URL('../../frontend/package.json',import.meta.url));
const playwright = require('@playwright/test');
const origin = new URL(process.argv[2]);
if (!['localhost','127.0.0.1'].includes(origin.hostname)) throw Error('Use an isolated local bake');
const poison = /Mutation turn limit reached|CommitRefused|overrun|poisoned|IterationLimit|Trap\(|refused (reply|action|advance)/i;
const places = [['paper','paper:front'],['choir-desk','choir-desk:'],['files','file:/'],
  ['mail','mailbox:inbox'],['settings','settings:root'],['podcasts','shows:'],
  ['notebook','notebook:'],['textures','textures:']];

async function sweep(engine) {
  const browser = await playwright[engine].launch();
  try {
    const page = await browser.newPage({viewport:{width:1440,height:900}});
    const failures = [];
    let reported=false;
    page.on('pageerror',err=>failures.push(err.message));
    page.on('crash',()=>failures.push('page crashed'));
    page.on('console',msg=>{
      const text=msg.text();
      if (poison.test(text) || (msg.type()==='error' && /Exact|Commit|Uncaught|TypeError|ReferenceError|RangeError|SyntaxError/i.test(text))) failures.push(text);
    });
    const id = key=>page.getByTestId(key);
    const frame = a=>id('desk-window-'+a);
    async function health() {
      const journal = await page.evaluate(isStaticWeb=>{
        if (window.exact?.journal) return Array.from(window.exact.journal,String).join('\n');
        // f120c7b3 emits JS turns, with no Exact 2 runner. Require positive
        // evidence of that emitter before relying on its console diagnostics.
        if (!isStaticWeb)
          throw Error('Missing Exact runner journal and no recognized Web turn runtime');
        return null;
      },staticWeb);
      if (journal===null) {
        if (!reported) console.warn(engine,'Exact 3 has no window.exact.journal. Checking turn refusals, page errors and frame changes.');
        reported=true;
      } else assert.doesNotMatch(journal,poison);
      assert.deepEqual(failures,[]);
    }
    async function drag(control,dx,dy) {
      const box = await control.boundingBox();
      assert.ok(box);
      const x=box.x+box.width/2,y=box.y+box.height/2;
      await page.mouse.move(x,y);
      await page.mouse.down();
      await page.mouse.move(x+dx,y+dy,{steps:8});
      await page.mouse.up();
    }
    const response=await page.goto(origin.href,{waitUntil:'domcontentloaded'});
    // The boot script may remove its own node. Inspect the actual response.
    const html=await (await page.request.get(response.url())).text();
    const staticWeb=html.includes('CommitRefused') && /exact-motion[.][a-f0-9]+[.]mjs/.test(html);
    await frame('radio:').waitFor();
    await health();
    const opened=['radio:'];
    for (let i=0;i<15;i++) {
      await id('bar-mark').click();
      const search=id('launcher-search');
      let address;
      if (i<places.length) {
        const [place,a]=places[i];
        address=a;
        await id('place-'+place).click();
      } else {
        const story=page.locator('[data-testid^="paper-story-"]').nth(i-places.length);
        address='pub:'+(await story.getAttribute('data-testid')).slice('paper-story-'.length);
        const title=(await story.innerText()).trim().split(/[\n.?!]/)[0].slice(0,48);
        await search.fill('');
        await search.fill(title);
        await id('search-hit-'+address).click();
      }
      await frame(address).waitFor();
      opened.push(address);
      if ([2,4,6,8,10,12,16].includes(opened.length)) {
        const control=op=>id('desk-window-'+op+'-'+address);
        assert.equal(await control('tile').count(),0);
        const before=await frame(address).boundingBox();
        await drag(control('focus'),-32,18);
        await drag(control('resize-se'),42,28);
        const after=await frame(address).boundingBox();
        assert.notDeepEqual(after,before);
        await control('maximize').click();
        await control('maximize').click();
        await control('minimize').click();
        await frame(address).waitFor({state:'hidden'});
        await id('bar-mark').click();
        await id('launcher-open-'+address).click();
        await frame(address).waitFor({state:'visible'});
        await frame(address).hover();
        await page.mouse.wheel(0,500);
        await health();
        console.log(engine,opened.length,'windows');
      }
    }
    const arranged=await frame(opened.at(-1)).boundingBox();
    await page.reload({waitUntil:'domcontentloaded'});
    for (const a of opened) await frame(a).waitFor({state:'attached'});
    assert.deepEqual(await frame(opened.at(-1)).boundingBox(),arranged);
    await health();
    console.log(engine,'restored all 16');
  } finally { await browser.close(); }
}
const engines=process.argv.slice(3);
for (const engine of engines.length ? engines : ['chromium','webkit']) {
  assert.ok(['chromium','webkit'].includes(engine));
  await sweep(engine);
}
