// Launch every private destination in the same tab. A new session must
// not inherit a prior reader. Untrusted mail markup must remain inert.
import {execFileSync} from 'node:child_process'
import assert from 'node:assert/strict'
import {readFileSync as readChart} from 'node:fs'
const scenario={type:'scenario',id:'s',caption:'Distance',as_of:'2026-01-01',params:[{name:'d',unit:'km',min:0,max:20,default:5,assumption:true}],outputs:[{name:'travel',unit:'km',expr:{op:'param',name:'d'}}]}
const para={type:'para',id:'lead',spans:[{kind:'text',text:'A '},{kind:'strong',text:'short'},{kind:'text',text:' line.'}]}
const matrix={type:'matrix',id:'grid',caption:'Revenue',columns:[{label:'Year'},{label:'2025',numeric:true},{label:'2026',numeric:true}],rows:[{cells:[{value:'Sales'},{value:'4'},{value:'6'}]}]}
const diagram={schema:'choir.texture_doc.v4',doc:{content:[JSON.parse(readChart(new URL('./desk-chart.test.json',import.meta.url))),scenario,para,matrix,
 {type:'code_block',content:[{type:'text',text:'Block specimen',marks:[{type:'strong'},{type:'emphasis'}]}]},
 {type:'paragraph',content:[{type:'text',text:'Inline specimen',marks:[{type:'strong'},{type:'emphasis'},{type:'code'}]}]}]}}
export async function workspaceCheck(page,base){
 const id=name=>page.getByTestId(name)
 const printing=await page.context().browser().newPage()
 await printing.setContent('<h1>Original pages</h1>')
 const png=await printing.screenshot({clip:{x:0,y:0,width:120,height:80}})
 const pdf=await printing.pdf()
 await printing.close()
 const attached={id:'file1',filename:'note.txt',size_bytes:4,status:'staged',sha256:'a'.repeat(64)}
 const wouldWarn=()=>page.evaluate(()=>!window.dispatchEvent(new Event('beforeunload',{cancelable:true})))
 let loseRead=false,lateWrites=0,abortedWrites=0
 let pdfReads=0
 let wakes=0
 let saves=0,approvals=0
 const delay=()=>{let resolve;const promise=new Promise(r=>resolve=r);return {promise,resolve}}
 const saving=delay(),releaseSave=delay(),approving=delay(),releaseApproval=delay()
 let copies=0,writes=0,owner='first',computer='c'
 let installs=0
 const pkgID="a".repeat(64)
 let reports=0,publications=0
 const routes=['**/api/autoradio/learning**','**/api/catalog/**','**/api/platform/takes**','**/api/platform/takes/**','**/api/computers/**','**/api/compute/recovery','**/api/platform/publications/resolve**','**/api/changelog**','**/auth/session','**/api/compute/status','**/api/files**','**/api/texture/**','**/api/email/**']
 const responses={
  '/api/changelog':{events:[{inbox_seq:2,changelog:{kind:'revision_committed',summary:'Saved my notebook',subject:{doc_id:'n'}}},{inbox_seq:1,changelog:{kind:'parent_used',summary:'Read the story',subject:{route_path:'/pub/texture/東京-1/v2'}}}]},
  '/api/autoradio/learning':{scorecard:{settled:9,heard_through:7,open:2},notebook:{found:true,lines:[{ref:'lesson:L1',text:'Harbour stories'}]},rows:[{claim_id:'claim',caused_by:'lesson:L1',title:'Harbour forecast',status:'settled',heard_through:true,p_heard:0.8}]},
  '/api/files':[{name:'Notes',type:'directory'},{name:'../escape',type:'file'},{name:'Large.md',type:'file'}],
  '/api/files/Notes':[{name:'One.md',type:'file',size:10},{name:'Picture.png',type:'file',size:512,modified:'2026-12-28T04:10:00Z'},{name:'Rates.csv',type:'file',size:256,modified:'2026-12-29T04:10:00Z'},{name:'Song.wav',type:'file'}],
  '/api/files/Imported documents':[{name:'Saved.md',type:'file',size:10},{name:'Zine.pdf',type:'file'},{name:'Zoo.epub',type:'file'},{name:'Zzz.docx',type:'file'}],
  '/api/texture/documents/book':{doc_id:'book',title:'Zine',current_revision_id:'page'},
  '/api/texture/revisions/page':{doc_id:'book',revision_id:'page',content:'Extracted pages'},
  '/api/texture/edition':{found:true,doc_id:'n'},
  '/api/texture/documents':{documents:[{doc_id:'n',title:'Field notes'}]},
  '/api/texture/documents/n':{document:{doc_id:'n',current_revision_id:'r',title:'Field notes'}},
  '/api/texture/revisions/r':{revision:{doc_id:'n',revision_id:'r',version_number:4,parent_revision_id:'v2',content:'# Notebook body\n\n[Read](https://example.invalid/story)'}},
  '/api/texture/revisions/v2':{doc_id:'n',revision_id:'v2',version_number:2,content:'Previous text'},
  '/api/email/aliases':{aliases:[{address:'me@example.invalid'}]},
  '/api/email/messages':{unread:5,messages:[{id:'m',subject:'A note',snippet:'First note'},{id:'r',subject:'Re: A note',snippet:'Second note'}]},
  '/api/email/messages/m':{message:{id:'m',subject:'A note',from_address:'sender@example.invalid'},text_body:'Plain message\n\n> Older reply\n\nLast paragraph',recipients:{cc:[{address:'desk@example.invalid'}]},html_body:'<table><tr><td><strong>Formatted alternative</strong></td></tr></table><a href="https://mail-tracker.invalid/link">Invoice</a><img src="https://mail-tracker.invalid/open" onerror="window.bad=true"><script>parent.bad=true</script>' }
 }
 const freshText='Fresh document\n\n**With a body** and [link](https://example.invalid/hello)'
 const firstSent=delay(),acknowledge=delay()
 let newWrites=0
 const handle=async r=>{
   const p=decodeURIComponent(new URL(r.request().url()).pathname)
   if(p==='/api/catalog/packages')return r.fulfill({json:{packages:[{package:'Notes',track:'author',head_release_id:pkgID}]}})
   if(p==='/api/catalog/releases/'+pkgID)return r.fulfill({json:{release_id:pkgID,listing:{record_id:pkgID,state:'listed',track:'author',seq:1},record:{track:'author',package:{name:'Notes'}},facts:{recorded:true,ceiling:[{grant:'ui.net.egress',args:['example.org']}]}}})
   if(p==='/api/computers/c/packages/installs'){
     if(r.request().method()==='POST'){
       assert.deepEqual(r.request().postDataJSON(),{release_id:pkgID,action:'install'})
       installs++
       return r.fulfill({status:202,json:{}})
     }
     return r.fulfill({json:{installs:[]}})
   }
   if(p==='/api/platform/takes/scoped'){
     assert.equal(r.request().method(),'POST')
     assert.equal(r.request().headers()['x-choir-expected-owner'],owner)
     const data=r.request().postDataBuffer()
     for(const part of ['name="audio"','name="duration_seconds"','name="transcript"','Test recording','ftyp'])assert(data.includes(part))
     publications++
     return r.fulfill({status:201,json:{take_id:'published',publisher:'Test',transcript:'Test recording',state:'live'}})
   }
   if(p==='/api/platform/takes')return r.fulfill({json:{takes:reports?[]:[{take_id:'abc',publisher:'North',transcript:'Our story'}]}})
   if(p==='/api/platform/takes/scoped/abc/report'){
     assert.equal(r.request().headers()['x-choir-expected-owner'],owner)
     assert.deepEqual(r.request().postDataJSON(),{reason:'spam'})
     reports++
     return r.fulfill({json:{take_id:'abc',reported:true}})
   }
   if(p==='/api/platform/publications/resolve'){
     const route=new URL(r.request().url()).searchParams.get('route')
     assert.equal(route,'/pub/texture/東京-1/v2')
     return r.fulfill({json:{route:{path:route,state:'active',bare:'/pub/texture/東京-1',permalink:route},
       publication:{title:'Tokyo',kind:'story',state:'published',id:'tokyo',slug:'東京-1'},
       version:{revision:2,id:'rev',content_hash:'a',source_revision_hash:'b',projection_hash:'c',manifest_hash:'d',published_at:'2026-12-27T20:00:00Z'},
       citations:[],references:[],artifact:{manifest_id:'test',media_type:'text/plain',render_model:[],content:'Story',body_doc:diagram}}})
   }
   if(p==='/auth/session'&&owner==='offline')return r.abort()
   if(p==='/auth/session')return r.fulfill({json:owner?{authenticated:true,user:{id:owner,email:'test@example.invalid'}}:{authenticated:false}})
   if(p==='/api/compute/status')return r.fulfill({json:{computers:[{computer_id:computer,current:true,desktop_id:'primary',state:'stopped'}],capabilities:{wake_current_computer:true}}})
   assert.equal(r.request().headers()['x-choir-computer'],computer)
   if(p==='/api/computers/c/lifecycle/status')return r.fulfill({json:{computer_id:computer,state:wakes?'active':'stopped'}})
   if(p==='/api/computers/c/update')return r.fulfill({json:{computer_id:computer,update_available:null}})
   if(p==='/api/compute/recovery'){
     assert.deepEqual(r.request().postDataJSON(),{action:'wake_verified_computer',expected_owner:owner,expected_computer:computer,desktop_id:'primary'})
     wakes++
     return r.fulfill({status:202,json:{ok:true}})
   }
   if(p.startsWith('/api/texture/documents')&&r.request().method()==='POST'){
     const {expected_owner,expected_computer}=r.request().postDataJSON()
     assert.equal(expected_owner,owner)
     assert.equal(expected_computer,computer)
   }
   if(p==='/api/texture/documents-scoped'&&r.request().method()==='POST'){
     const made={doc_id:'new',title:r.request().postDataJSON().title,owner_id:owner}
     responses['/api/texture/documents/new']=made
     return r.fulfill({status:201,json:made})
   }
   if(p==='/api/texture/documents/new/revisions'){
     const {content,metadata,expect_empty,parent_revision_id}=r.request().postDataJSON()
     newWrites++
     assert.equal(newWrites<=2,true)
     if(newWrites===1){
       assert.equal(expect_empty,true)
       assert.equal(content,'Fresh document\n\nWith a body and link')
       assert.equal(metadata.editor_markdown,freshText)
       firstSent.resolve()
       await acknowledge.promise
     }else{
       assert.equal(parent_revision_id,'fresh1')
       assert.equal(metadata.editor_markdown,freshText+'!')
     }
     assert.equal(responses['/api/texture/documents/new'].title,'Fresh document')
     const revision_id='fresh'+newWrites
     responses['/api/texture/documents/new'].current_revision_id=revision_id
     const revision=responses['/api/texture/revisions/'+revision_id]={doc_id:'new',revision_id,content,metadata,parent_revision_id}
     return r.fulfill({status:201,json:revision})
   }
   if(loseRead && p==='/api/texture/documents/n'){
     loseRead=false
     return r.abort()
   }
   if(p==='/api/texture/documents/n/revisions'&&r.request().method()==='POST'){
     if(r.request().postDataJSON().content==='Recover this note'){
       assert.equal(r.request().postDataJSON().parent_revision_id,'late')
       if(++abortedWrites===1)return r.abort()
       responses['/api/texture/documents/n'].document.current_revision_id='retry'
       const revision=responses['/api/texture/revisions/retry']={doc_id:'n',revision_id:'retry',parent_revision_id:'late',content:'Recover this note'}
       return r.fulfill({status:201,json:revision})
     }
     if(r.request().postDataJSON().content==='Delayed confirmation'){
       lateWrites++
       assert.equal(r.request().postDataJSON().parent_revision_id,'next')
       responses['/api/texture/documents/n'].document.current_revision_id='late'
       const revision=responses['/api/texture/revisions/late']={doc_id:'n',revision_id:'late',parent_revision_id:'next',content:'Delayed confirmation'}
       loseRead=true
       return r.fulfill({status:201,json:revision})
     }
     if(r.request().postDataJSON().content==='Independent draft')return r.fulfill({status:400,json:{}})
     writes++
     const payload=r.request().postDataJSON()
     assert.equal(payload.parent_revision_id,writes===1?'r':'other')
     assert.equal(payload.content,'Changed note')
     if(writes===1){
       responses['/api/texture/documents/n'].document.current_revision_id='other'
       responses['/api/texture/revisions/other']={doc_id:'n',revision_id:'other',parent_revision_id:'r',content:'Another edit'}
       return r.fulfill({status:409,json:{}})
     }
     responses['/api/texture/documents/n'].document.current_revision_id='next'
     responses['/api/texture/revisions/next']={doc_id:'n',revision_id:'next',parent_revision_id:'other',content:payload.content}
     return r.fulfill({status:201,json:responses['/api/texture/revisions/next']})
   }
   if(p.startsWith('/api/files/Notes/upload-')){
     if(r.request().method()==='PUT'){
       assert.equal(r.request().postDataBuffer().toString(),'Uploaded note')
       return r.fulfill({json:{status:'updated'}})
     }
     assert.equal(r.request().method(),'PATCH')
     assert.equal(r.request().postDataJSON().move_to,'/Notes/One 2.md')
     responses['/api/files/Notes'].push({name:'One 2.md',type:'file'})
     return r.fulfill({json:{status:'moved'}})
   }
   if(p==='/api/files/Imported documents/Zzz.docx'){
     const path=new URL('../AutoradioLab/test-epub.ts',import.meta.url).pathname
     assert.equal(r.request().method(),'GET')
     return r.fulfill({body:execFileSync('bun',['-e',`import {makeZip} from ${JSON.stringify(path)}; process.stdout.write(makeZip([{name:'word/document.xml',data:'<w:p><w:r><w:t>Original paragraph</w:t></w:r></w:p>'}]))`])})
   }
   if(p==='/api/files/Imported documents/Zoo.epub'){
     const path=new URL('../AutoradioLab/test-epub.ts',import.meta.url).pathname
     return r.fulfill({body:execFileSync('bun',['-e',`import {book} from ${JSON.stringify(path)}; process.stdout.write(book({chapters:[
       {id:'c1',file:'ch1.xhtml',xhtml:'<html><body><h1>One</h1><img src="ill.png" alt="Harbour"/><p>The harbour at dawn.</p><img src="ill.png" alt="Evening"/></body></html>'},
       {id:'c2',file:'ch2.xhtml',xhtml:'<html><body><p>Quoted words here.</p></body></html>'}
     ],extra:[{name:'OEBPS/ill.png',data:Buffer.from('${png.toString("base64")}','base64')}]}))`])})
   }
   if(p==='/api/texture/files/open-scoped'){
     assert.equal(r.request().postDataJSON().expected_owner,owner)
     assert.equal(r.request().postDataJSON().expected_computer,computer)
     if(++copies===1)return r.fulfill({json:{doc_id:'book',current_revision_id:'empty'}})
     assert.equal(r.request().postDataJSON().source_path,'Imported documents/Zine.pdf')
     return r.fulfill({status:201,json:{doc_id:'book',current_revision_id:'page'}})
   }
   if(p==='/api/email/attachments'){
     assert.equal(r.request().postDataBuffer().toString(),'Note')
     return r.fulfill({status:201,json:attached})
   }
   if(p==='/api/email/drafts'&&r.request().method()==='POST'){
     saves++
     if(saves===2){
       saving.resolve()
       await releaseSave.promise
       return r.fulfill({status:201,json:{id:'draft1',version_hash:'first'}})
     }
     const body=r.request().postDataJSON()
     assert.equal(body.reply_to_message_id,'m')
     assert.equal(body.text_body,'A private reply')
     assert.deepEqual(body.to_addresses,['sender@example.invalid'])
     assert.deepEqual(body.attachment_ids,['file1'])
     const record={...body,attachments:[{...attached,status:'draft_pending_owner_approval'}],id:'draft1',version_hash:'first',status:'draft_pending_owner_approval'}
     responses['/api/email/drafts/draft1']=record
     responses['/api/email/drafts']={drafts:[record]}
     return r.fulfill({status:201,json:record})
   }
   if(p==='/api/email/drafts/lost/approval-email'){
     approvals++
     approving.resolve()
     await releaseApproval.promise
     return r.fulfill({status:202,json:{status:'sent'}})
   }
   if(p==='/api/email/drafts/draft1/approval-email'){
     approvals++
     return r.fulfill({status:202,json:{status:'sent'}})
   }
   if(p==='/api/files/Imported documents/Zine.pdf'){
     pdfReads++
     return r.fulfill({body:pdf,headers:{'content-disposition':'attachment; filename="Zine.pdf"'}})
   }
   if(p==='/api/files/Notes/Song.wav'){
     const wav=Buffer.alloc(80044,128)
     wav.write('RIFF');wav.writeUInt32LE(80036,4);wav.write('WAVEfmt ',8);wav.writeUInt32LE(16,16)
     wav.writeUInt16LE(1,20);wav.writeUInt16LE(1,22);wav.writeUInt32LE(8000,24);wav.writeUInt32LE(8000,28)
     wav.writeUInt16LE(1,32);wav.writeUInt16LE(8,34);wav.write('data',36);wav.writeUInt32LE(80000,40)
     return r.fulfill({body:wav,headers:{'content-disposition':'attachment; filename="Song.wav"'}})
   }
   if(p==='/api/files/Notes/Rates.csv')return r.fulfill({body:'City,Year,Rate,Change,Total\n"Port, Maine",2026,2,4,6'})
   if(p==='/api/files/Notes/Picture.png')return r.fulfill({body:png,headers:{'content-disposition':'attachment; filename="Picture.png"'}})
   if(p==='/api/files/Large.md')return r.fulfill({body:Buffer.alloc(5000001)})
   if(p.endsWith('/One.md'))return r.fulfill({body:'- Private text [Harbour](https://example.invalid/port) and [blocked](javascript:foo)'})
   if(p.endsWith('.md'))return r.fulfill({body:'Private text'})
   if(!responses[p])return r.abort()
   return r.fulfill({json:responses[p]})
 }
 for(const pattern of routes)await page.route(pattern,handle)
 try{
  await page.goto(base)
  const open=async name=>{await id('bar-mark').click();await id('menu-'+name).click()}
  await page.setViewportSize({width:1280,height:900})
  responses['/api/texture/documents'].documents.push({doc_id:'book',title:'Zine'})
  // Restore only scoped window membership, never a private body or draft.
  const layoutKey='choir.exact3.desktop.v1'
  const stored=()=>page.evaluate(k=>sessionStorage.getItem(k),layoutKey)
  await open('choir-desk')
  await page.waitForFunction(k=>JSON.parse(sessionStorage.getItem(k))?.desk,layoutKey)
  await page.reload()
  await id('size-Choir Desk').waitFor()
  await id('close-Choir Desk').click()
  await id('minimize-home').click()
  await page.waitForFunction(k=>JSON.parse(sessionStorage.getItem(k))?.minimized?.includes('home'),layoutKey)
  await page.reload()
  await page.waitForFunction(()=>document.querySelector('[data-testid="frame-home"]')?.inert)
  await open('radio')
  await id('size-home').waitFor()
  await open('mail')
  await id('item-Mail-0').waitFor()
  await id('minimize-Mail').click()
  await open('files')
  await id('item-Files-0').waitFor()
  const filesPage=id('frame-Files').getByTestId('workspace-scroll')
  assert.ok(await filesPage.evaluate(el=>el.getBoundingClientRect().top-el.closest('[data-testid="frame-Files"]').getBoundingClientRect().top<3))
  await open('textures')
  await id('item-Textures-1').click()
  await id('frame-document-1').getByText('Extracted pages',{exact:true}).waitFor()
  await page.waitForFunction(k=>sessionStorage.getItem(k)?.includes('book'),layoutKey)
  const layout=await stored()
  assert.doesNotMatch(layout,/Zine|Extracted pages|First note|Large.md/)
  const before=writes
  await page.reload()
  await id('frame-document-1').getByText('Extracted pages',{exact:true}).waitFor()
  await id('item-Files-0').waitFor({state:'attached'})
  assert.equal(await id('frame-Mail').evaluate(el=>getComputedStyle(el).opacity),'0')
  await id('close-document-1').click()
  await page.waitForFunction(k=>sessionStorage.getItem(k)&&!sessionStorage.getItem(k).includes('book'),layoutKey)
  await page.reload()
  await id('item-Textures-1').waitFor()
  assert.equal(await id('frame-document-1').count(),0)
  for(const swap of ['computer','member','logout']){
    await page.evaluate(([k,v])=>sessionStorage.setItem(k,v),[layoutKey,layout])
    computer=swap==='computer'?'away':'c'
    owner=swap==='member'?'other':swap==='logout'?'':'first'
    await page.reload()
    await page.waitForFunction(k=>!sessionStorage.getItem(k),layoutKey)
    await id('bar-mark').click()
    await id('launcher-dock').waitFor()
    for(const name of ['Mail','Files','Textures','document-1'])assert.equal(await id('frame-'+name).count(),0)
  }
  // A signed-out Mail gate must neither persist nor displace public windows.
  await page.goto(base)
  await open('choir-desk')
  await id('size-Choir Desk').waitFor()
  // Clear the settled Desk snapshot so only the gate write can pass.
  await page.waitForFunction(k=>JSON.parse(sessionStorage.getItem(k))?.desk,layoutKey)
  await page.evaluate(k=>sessionStorage.removeItem(k),layoutKey)
  await open('mail')
  await id('size-Mail').waitFor()
  await page.waitForFunction(k=>{
    const saved=JSON.parse(sessionStorage.getItem(k))
    return saved?.desk && saved.visits?.length===0
  },layoutKey)
  await page.reload()
  await id('size-Choir Desk').waitFor()
  assert.equal(await id('frame-Mail').count(),0)
  assert.equal(writes,before)
  owner='first'
  computer='c'
  await page.goto(base)
  await open('mail')
  await id('item-Mail-0').waitFor()
  await id('zoom-Mail').click()
  owner='other'
  await open('files')
  await id('item-Files-0').waitFor()
  await open('mail')
  await id('size-Mail').waitFor()
  owner='first'
  await page.goto(base)
  await open('textures')
  const list=id('frame-Textures'),first=id('frame-document-1'),second=id('frame-document-2')
  const select=async n=>list.getByTestId('item-Textures-'+n).click()
  await select(0)
  const type=async (field,text)=>{await field.click();await page.keyboard.press('ControlOrMeta+a');await page.keyboard.insertText(text)}
  await first.getByTestId('move-document-1').filter({hasText:'Field notes'}).waitFor()
  await type(id('texture-source'),'Independent draft')
  await id('close-document-1').click()
  await first.getByTestId('discard-writing').waitFor()
  await open('textures')
  await select(1)
  await second.getByText('Extracted pages',{exact:true}).waitFor()
  assert.notEqual((await first.boundingBox()).x,(await second.boundingBox()).x)
  await open('textures')
  await select(0)
  await page.waitForFunction(()=>document.activeElement?.closest('[data-testid=frame-document-1]'))
  assert.equal(await page.locator('[data-testid^=frame-document-]').count(),2)
  assert.equal(await first.getByTestId('texture-source').evaluate(el=>el.value),'Independent draft')
  await first.getByTestId('discard-writing').click()
  await first.getByTestId('discard-writing').click()
  await id('close-document-1').click()
  await first.waitFor({state:'detached'})
  await second.getByText('Extracted pages',{exact:true}).waitFor()
  await page.waitForFunction(()=>document.activeElement?.closest('[data-testid=frame-Textures]'))
  await list.getByTestId('edit-Textures').click()
  const created=id('frame-document-3')
  const sheet=created.getByTestId('texture-source')
  await sheet.waitFor()
  assert.ok(await sheet.evaluate(el=>el.isContentEditable))
  assert.equal(await id('texture-title').count(),0)
  await page.waitForFunction(()=>document.activeElement?.id==='writing-document-3')
  assert.equal(await sheet.evaluate(el=>getComputedStyle(el).outlineStyle),'none')
  const editorTop=(await sheet.boundingBox()).y
  const mountedEditor=await sheet.elementHandle()
  await page.keyboard.insertText(freshText)
  await Promise.race([firstSent.promise,page.waitForTimeout(3500)])
  assert.equal(newWrites,1)
  assert.equal(await wouldWarn(),true)
  assert.ok(Math.abs((await sheet.boundingBox()).y-editorTop)<=1)
  await page.keyboard.insertText('!')
  acknowledge.resolve()
  await page.waitForFunction(()=>document.activeElement?.value.endsWith('!') && document.activeElement.id==='writing-document-3')
  assert.ok(await mountedEditor.evaluate(el=>el.isConnected))
  assert.equal(await id('save-texture').count(),0)
  await created.getByTestId('texture-state').filter({hasText:'Saved'}).waitFor()
  await created.getByTestId('body-Textures').filter({hasText:'With a body'}).waitFor()
  assert.equal(newWrites,2)
  assert.equal(await wouldWarn(),false)
  assert.ok(Math.abs((await sheet.boundingBox()).y-editorTop)<=1)
  assert.match(await id('move-document-3').innerText(),/Fresh document/)
  assert.ok(await mountedEditor.evaluate(el=>el===document.activeElement))
  await created.getByText('Refresh',{exact:true}).click()
  await created.getByTestId('body-Textures').filter({hasText:'With a body'}).waitFor()
  assert.equal(await sheet.evaluate(el=>el.value),freshText+'!')
  assert.equal(await page.locator('[data-testid^=frame-document-]').count(),2)
  await id('close-document-3').click()
  await page.setViewportSize({width:390,height:844})
  await select(1)
  await second.getByTestId('back-Textures').click()
  await list.getByTestId('item-Textures-1').waitFor()
  assert.equal(await list.getByTestId('body-Textures').count(),0)
  responses['/api/texture/documents'].documents.pop()
  await page.setViewportSize({width:390,height:844})
  await page.reload()
  await id('bar-mark').click()
  await id('menu-settings').click()
  for(const name of ['library','activity','takes','computers'])assert.equal(await id('menu-'+name).count(),0)
  // Exercise the retained recording host without mounting a Takes app.
  // This suite runs with Chromium's fake devices. Generate audio locally
  // and intercept every request in this isolated page.
  const recording=await page.context().browser().newPage()
  try{
    const source=execFileSync('bun',['build',new URL('record-web.ts',import.meta.url).pathname,'--target=browser'])
    await recording.route('**/*',r=>{
      const path=new URL(r.request().url()).pathname
      if(path==='/record-test')return r.fulfill({contentType:'text/html',body:'<audio></audio>'})
      if(path==='/record-test.mjs')return r.fulfill({contentType:'text/javascript',body:source})
      if(path==='/api/platform/takes/scoped')return handle(r)
      return r.abort()
    })
    await recording.goto('https://choir.news/record-test')
    const results=await recording.evaluate(async owner=>{
      const {capture,recordOp}=await import('/record-test.mjs')
      const context=new AudioContext()
      const output=context.createMediaStreamDestination()
      Object.defineProperty(navigator,'mediaDevices',{value:{getUserMedia:async()=>output.stream.clone()}})
      const tone=context.createOscillator()
      tone.connect(output)
      tone.start()
      await context.resume()
      const states=[]
      for(const key of ['record-1','record-2']){
        const result=capture(key)
        await new Promise(resolve=>setTimeout(resolve,3900))
        await recordOp(key,owner,'stop','')
        states.push((await result).state)
        if(key==='record-1')await capture('')
        states.push((await recordOp(key,owner,'publish','Test recording')).state)
      }
      await context.close()
      return states
    },owner)
    assert.deepEqual(results,['review','gone','review','published'])
    assert.equal(publications,1)
  } finally {await recording.close()}
  await page.goto(base+'pub/texture/'+encodeURIComponent('東京-1')+'/v2')
  await id('reader-title').filter({hasText:'Tokyo'}).waitFor()
  await id('texture-chart').filter({hasText:'Temperature'}).waitFor()
  await id('texture-chart').getByText('Morning').click()
  await id('desk-expanded').waitFor()
  for(const sample of ['Block specimen','Inline specimen']){
    const style=await id('typed-prose').getByText(sample,{exact:true}).evaluate(el=>{
      const s=getComputedStyle(el)
      return [s.fontWeight,s.fontStyle,s.fontFamily]
    })
    assert.deepEqual(style.slice(0,2),['700','italic'])
    assert.match(style[2],/monospace/)
  }
  assert.ok(await id('typed-prose').filter({hasText:'short'}).evaluate(el=>el.offsetHeight<40))
  assert.ok(await id('typed-grid').evaluate(el=>el.scrollWidth<=el.clientWidth+1))
  await id('scenario-up').click()
  await id('scenario-output').filter({hasText:'6 km'}).waitFor()
  await id('scenario-reset').click()
  await id('scenario-output').filter({hasText:'5 km'}).waitFor()
  await id('reader-close').click()
  await page.goto(base)
  await open('files')
  await id('item-Files-0').click()
  const firstFile=async name=>id('item-Files-0').filter({hasText:name}).waitFor()
  await firstFile('One.md')
  assert.equal(await id('frame-Files').getByText(/NaN kB/).count(),0)
  await id('files-search').fill('rates')
  await firstFile('Rates.csv')
  await id('files-search').fill('')
  await id('crumb-0').click()
  await firstFile('Notes')
  await id('item-Files-0').click()
  await firstFile('One.md')
  await id('order-size').click()
  await firstFile('Picture.png')
  await id('order-size').click()
  await firstFile('Song.wav')
  await id('order-modified').click()
  await firstFile('Rates.csv')
  await id('order-kind').click()
  await firstFile('Song.wav')
  await id('order-name').click()
  await id('order-modified').click()
  await firstFile('Rates.csv')
  await id('item-Files-0').click()
  await id('typed-grid').getByText('Port, Maine',{exact:true}).waitFor()
  await id('back-Files').click()
  await firstFile('One.md')
  await id('item-Files-0').filter({hasText:'One.md'}).click()
  await id('body-Files').filter({hasText:'Private text'}).waitFor()
  assert.equal(await id('source-Files').count(),0)
  const prose=id('body-Files')
  assert.equal((await prose.innerText()).split('Harbour').length,2)
  assert.equal(await prose.locator('a').count(),1)
  assert.ok(await prose.locator('a').evaluate(a=>[...a.parentElement.querySelectorAll('*')].every(el=>getComputedStyle(el).display==='inline')))
  assert.equal(await prose.locator('a').getAttribute('href'),'https://example.invalid/port')
  await id('back-Files').click()
  await id('item-Files-0').filter({hasText:'One.md'}).waitFor()
  await id('item-Files-1').filter({hasText:'Picture.png'}).click()
  const picture=page.locator('img[alt="Picture.png"]')
  await picture.waitFor()
  const pictureURL=await picture.evaluate(async el=>{await el.decode();return el.src})
  assert.deepEqual(await picture.evaluate(el=>[el.naturalWidth,el.naturalHeight]),[120,80])
  assert.match(pictureURL,/^blob:https:\/\/choir.news\//)
  const fit=await picture.boundingBox()
  await id('picture-plus').click()
  await id('picture-plus').click()
  assert.ok((await picture.boundingBox()).width>=fit.width*1.9)
  assert.ok(await id('picture-pan').evaluate(el=>{
    el.scrollTo(65,55)
    return el.scrollLeft>0 && el.scrollTop>0
  }))
  await id('picture-fit').click()
  assert.equal((await picture.boundingBox()).width,fit.width)
  assert.equal(await picture.evaluate(el=>el.src),pictureURL)
  await id('back-Files').click()
  await picture.waitFor({state:'detached'})
  await id('item-Files-2').filter({hasText:'Rates.csv'}).click()
  await id('typed-grid').getByText('Port, Maine',{exact:true}).waitFor()
  assert.ok(await id('typed-grid').evaluate(el=>el.scrollWidth>el.clientWidth))
  await id('back-Files').click()
  assert.equal(await page.evaluate(async url=>fetch(url).then(()=>true,()=>false),pictureURL),false)
  await id('item-Files-3').filter({hasText:'Song.wav'}).click()
  const player=page.locator('audio[aria-label="Song.wav"]')
  await player.waitFor()
  assert.ok(await player.evaluate(el=>el.controls && el.paused && !el.autoplay))
  // Seed a paused programme with the same local fixture. A shadow-tree
  // player cannot bubble its media events to the main document.
  await player.evaluate(async el=>{
    const probe=document.createElement('audio')
    probe.id='radio-audio'
    probe.src=el.src
    document.body.append(probe)
    await probe.play()
    probe.pause()
    window.testProgramme=probe
    navigator.mediaSession.metadata=new MediaMetadata({title:'Test programme'})
  })
  await page.waitForFunction(()=>navigator.mediaSession.playbackState==='paused')
  const mediaUrl=await player.evaluate(async el=>{await el.play();return el.src})
  assert.ok(await page.evaluate(()=>{
    const detached=navigator.mediaSession.playbackState==='none'&&!navigator.mediaSession.metadata
    window.testProgramme.remove()
    return detached
  }))
  assert.match(mediaUrl,/^blob:https:\/\/choir.news\//)
  await page.evaluate(()=>window.dispatchEvent(new Event("blur")))
  assert.ok(await player.evaluate(el=>el.paused))
  await player.evaluate(el=>el.play())
  await player.evaluate(el=>window.probePlayer=el)
  await id('back-Files').click()
  await player.waitFor({state:'detached'})
  assert.ok(await page.evaluate(async url=>window.probePlayer.paused && await fetch(url).then(()=>false,()=>true),mediaUrl))
  const picked=page.waitForEvent('filechooser')
  await id('upload-Files').click()
  await (await picked).setFiles({name:'One.md',mimeType:'text/markdown',buffer:Buffer.from('Uploaded note')})
  await id('item-Files-0').or(id('item-Files-1')).filter({hasText:'One 2.md'}).waitFor()
  const note=responses['/api/texture/revisions/r'].revision
  const short=note.content
  note.content+=('\n\nA long paragraph with enough words to wrap on this screen.').repeat(31)
  await open('notebook')
  await id('body-My notebook').filter({hasText:'Notebook body'}).waitFor()
  assert.equal(await id('source-My notebook').count(),0)
  const notebook=id('body-My notebook').getByTestId('texture-source')
  await id('notebook-score').click()
  await id('body-My notebook').filter({hasText:'7 of 9'}).waitFor()
  await id('frame-My notebook').getByText('Harbour forecast',{exact:true}).waitFor()
  await id('notebook-line-0').click()
  await id('body-My notebook').filter({hasText:'Harbour stories'}).waitFor()
  await id('frame-My notebook').getByText('Harbour forecast',{exact:true}).waitFor()
  await id('back-My notebook').click()
  await id('body-My notebook').filter({hasText:'7 of 9'}).waitFor()
  assert.equal(await notebook.count(),0)
  await id('back-My notebook').click()
  await notebook.waitFor()
  assert.ok(await notebook.evaluate(el=>el.isContentEditable))
  assert.equal(await notebook.evaluate(el=>el.value),note.content)
  assert.ok(await notebook.evaluate(el=>{el.scrollTop=450;return el.scrollTop>400&&el.scrollWidth===el.clientWidth}))
  note.content=short
  assert.ok(await notebook.evaluate(el=>el.clientHeight>550 && !el.innerText.includes('# Notebook')))
  responses['/api/texture/documents'].documents.push({doc_id:'weather',title:'Weather'})
  responses['/api/texture/documents/weather']={doc_id:'weather',title:'Weather',current_revision_id:'degrees'}
  responses['/api/texture/revisions/degrees']={doc_id:'weather',revision_id:'degrees',source_entities:[{source_entity_id:'src_paper',target:{kind:'web_url',uri:'https://example.invalid/report'},display:{title:'Weather report'}}],body_doc:diagram,content:'Fallback'}
  await open('textures')
  await id('item-Textures-1').click()
  await id('body-Textures').getByTestId('texture-chart').getByText('Evening').waitFor()
  assert.equal(await id('body-Textures').getByTestId('texture-source').count(),0)
  await id('body-Textures').getByTestId('typed-citation').first().click()
  assert.equal(await id('typed-source').locator('a').getAttribute('href'),'https://example.invalid/report')
  await id('typed-source').getByText('Weather report').waitFor()
  responses['/api/texture/documents'].documents.pop()
  await id('back-Textures').click()
  await id('item-Textures-0').click()
  await id('body-Textures').filter({hasText:'Notebook body'}).waitFor()
  await id('item-Textures-0').filter({hasText:'Previous'}).click()
  await id('body-Textures').filter({hasText:'Previous text'}).waitFor()
  assert.equal(await id('source-Textures').count(),0)
  assert.equal(await id('body-Textures').getByTestId('texture-source').count(),0)
  await id('back-Textures').click()
  await id('body-Textures').filter({hasText:'Notebook body'}).waitFor()
  assert.ok(await id('body-Textures').getByTestId('texture-source').evaluate(el=>el.isContentEditable))
  assert.equal(await id('frame-Textures').getByRole('button',{name:/^(Save|Edit|Preview|Markdown source|Reading view)$/}).count(),0)
  await type(id('frame-Textures').getByTestId('texture-source'),'Changed note')
  await page.setViewportSize({width:1024,height:768})
  assert.equal(await id('frame-Textures').getByTestId('texture-source').evaluate(el=>el.value),'Changed note')
  await page.setViewportSize({width:390,height:844})
  await id('frame-Textures').getByTestId('texture-state').filter({hasText:'changed'}).waitFor()
  assert.equal(await id('frame-Textures').getByTestId('texture-source').evaluate(el=>el.value),'Changed note')
  assert.equal(writes,1)
  await id('conflict-body').filter({hasText:'Another edit'}).waitFor()
  await id('use-parent').click()
  await id('body-Textures').filter({hasText:'Changed note'}).waitFor()
  await id('frame-Textures').getByTestId('texture-state').filter({hasText:'Saved'}).waitFor()
  assert.equal(writes,2)
  const active=id('frame-Textures')
  await type(active.getByTestId('texture-source'),'Delayed confirmation')
  await active.getByTestId('texture-state').filter({hasText:'unconfirmed'}).waitFor()
  assert.equal(await wouldWarn(),true)
  await active.getByTestId('check-writing').click()
  await active.getByTestId('use-parent').filter({hasText:'Already saved'}).click()
  await active.getByTestId('texture-state').filter({hasText:'Saved'}).waitFor()
  assert.equal(await wouldWarn(),false)
  assert.equal(lateWrites,1)
  assert.equal(await active.getByTestId('texture-source').evaluate(el=>el.value),'Delayed confirmation')
  await type(active.getByTestId('texture-source'),'Recover this note')
  await active.getByTestId('texture-state').filter({hasText:'unconfirmed'}).waitFor()
  assert.equal(await id('retry-checked').count(),0)
  await active.getByTestId('check-writing').click()
  await active.getByTestId('retry-checked').waitFor()
  assert.equal(abortedWrites,1)
  await active.getByTestId('retry-checked').click()
  await active.getByTestId('texture-state').filter({hasText:'Saved'}).waitFor()
  assert.equal(abortedWrites,2)
  await open('imported')
  await id('item-Imported documents-0').click()
  await id('body-Imported documents').filter({hasText:'Private text'}).waitFor()
  await id('back-Imported documents').click()
  await id('item-Imported documents-3').click()
  await id('body-Imported documents').filter({hasText:'Original paragraph'}).waitFor()
  assert.equal(await id('source-Imported documents').count(),0)
  assert.equal(copies,0)
  await id('back-Imported documents').click()
  await id('item-Imported documents-2').click()
  await id('item-Imported documents-1').filter({hasText:'Second Chapter'}).click()
  await id('body-Imported documents').filter({hasText:'Quoted words here.'}).waitFor()
  await id('chapter-previous').click()
  const plate=page.locator('img[alt="Harbour"]')
  await plate.waitFor()
  await plate.evaluate(img=>img.decode())
  const local=await plate.evaluate(img=>img.src)
  assert.ok(local.startsWith('blob:'))
  assert.equal(await page.locator('img[alt="Evening"]').evaluate(img=>img.src),local)
  assert.equal(await plate.evaluate(img=>img.naturalWidth),120)
  await id('chapter-next').click()
  await plate.waitFor({state:'detached'})
  await page.waitForFunction(url=>fetch(url).then(()=>false,()=>true),local,{timeout:3000})
  await id('body-Imported documents').filter({hasText:'Quoted words here.'}).waitFor()
  assert.equal(copies,0)
  await id('back-Imported documents').click()
  await id('item-Imported documents-0').filter({hasText:'First Chapter'}).waitFor()
  await id('back-Imported documents').click()
  await id('item-Imported documents-0').click({button:'right'})
  await id('download-original').click()
  await page.getByText('Could not download this file.',{exact:false}).waitFor()
  await page.keyboard.press('Escape')
  const zine=id('item-Imported documents-1')
  await zine.click({button:'right'})
  await id('extract-copy').waitFor()
  assert.equal(await page.getByText('Could not download this file.',{exact:false}).count(),0)
  assert.equal(pdfReads,0)
  assert.equal(copies,0)
  await page.keyboard.press('Escape')
  await zine.click()
  const viewer=page.locator('iframe[title="Zine.pdf"]')
  await viewer.waitFor()
  await id('viewer-actions').click()
  await id('extract-copy').waitFor()
  await page.keyboard.press('Escape')
  assert.equal(copies,0)
  const originalHeight=(await viewer.boundingBox()).height
  await page.setViewportSize({width:390,height:600})
  await page.waitForFunction(h=>[...document.querySelectorAll('[data-testid^="pdf-slot-"]')].some(slot=>slot.clientHeight>0&&slot.clientHeight<h),originalHeight)
  await page.setViewportSize({width:390,height:844})
  const pdfUrl=await viewer.getAttribute('src')
  assert.match(pdfUrl,/^blob:https:\/\/choir.news\//)
  assert.equal(await page.evaluate(async url=>(await fetch(url)).headers.get('content-type'),pdfUrl),'application/pdf')
  assert.equal(pdfReads,1)
  await id('back-Imported documents').click()
  await viewer.waitFor({state:'detached'})
  assert.equal(await page.evaluate(async url=>fetch(url).then(()=>true,()=>false),pdfUrl),false)
  await zine.click({button:'right'})
  const downloaded=page.waitForEvent('download')
  await id('download-original').click()
  const original=await downloaded
  assert.equal(original.suggestedFilename(),'Zine.pdf')
  assert.equal(await original.failure(),null)
  assert.equal(copies,0)
  await id('extract-copy').click()
  await page.getByText('Could not confirm a copy.',{exact:false}).waitFor()
  await id('extract-copy').click()
  await id('extract-copy').waitFor({state:'hidden'})
  await id('body-Imported documents').filter({hasText:'Extracted pages'}).waitFor()
  await id('back-Imported documents').click()
  await zine.waitFor()
  await page.getByRole('button',{name:'Actions for Zine.pdf'}).click()
  await id('read-copy').waitFor()
  await page.keyboard.press('Escape')
  assert.equal(copies,2)
  await open('mail')
  await id('mail-inbox').waitFor()
  await id('item-Mail-0').waitFor()
  assert.ok((await id('item-Mail-0').boundingBox()).y<122,'inbox opens within two rows')
  assert.match(await id('mail-inbox').innerText(),/5/)
  await id('mail-find').click()
  await page.waitForFunction(()=>document.activeElement?.dataset.testid==="mail-filter")
  await id('mail-filter').fill('no matching phrase')
  await page.getByText('No matches on this page.').waitFor()
  await id('mail-filter').fill('SECOND NOTE')
  await id('item-Mail-0').filter({hasText:'2 messages'}).waitFor()
  await mailFolderCheck(page)
  assert.equal(await id('item-Mail-0').evaluate(el=>getComputedStyle(el).textAlign),'left')
  await id('item-Mail-0').filter({hasText:'2 messages'}).click()
  await id('item-Mail-0').filter({hasText:'First note'}).click()
  await id('body-Mail').filter({hasText:'Plain message'}).waitFor()
  assert.equal(await page.evaluate(()=>!!window.bad),false)
  await id('mail-envelope').filter({hasText:'Cc desk@example.invalid'}).waitFor()
  await id('body-Mail').getByText('Last paragraph').waitFor()
  const older=id('body-Mail').getByText('Older reply',{exact:true})
  assert.equal(await older.count(),0)
  await id('mail-quote-1').click()
  await older.waitFor()
  await id('mail-quote-1').click()
  await older.waitFor({state:'detached'})
  await id('mail-envelope').filter({hasText:'sender@example.invalid'}).waitFor()
  const mailFrame=id('mail-original').locator('iframe')
  assert.equal(await mailFrame.count(),0)
  let tracked=0
  await page.route('https://mail-tracker.invalid/**',r=>{tracked++;return r.abort()})
  await id('toggle-original').click()
  await mailFrame.waitFor()
  assert.equal(await mailFrame.getAttribute('sandbox'),'')
  assert.equal(await mailFrame.getAttribute('referrerpolicy'),'no-referrer')
  const doc=mailFrame.contentFrame()
  await doc.locator('table td strong').filter({hasText:'Formatted alternative'}).waitFor()
  assert.equal(await doc.locator('script, [onerror], img[src], a[href]').count(),0)
  assert.match(await doc.locator('meta[http-equiv="Content-Security-Policy"]').getAttribute('content'),/default-src 'none'/)
  assert.equal(await page.evaluate(()=>!!window.bad),false)
  assert.equal(tracked,0)
  await id('toggle-original').click()
  await mailFrame.waitFor({state:'detached'})
  await id('body-Mail').getByText('Last paragraph').waitFor()
  await id('toggle-original').click()
  await mailFrame.waitFor()
  await id('reply-mail').click()
  await mailFrame.waitFor({state:'detached'})
  assert.equal(tracked,0)
  await page.unroute('https://mail-tracker.invalid/**')
  await page.setViewportSize({width:320,height:440})
  await id('mail-body').fill('A private reply')
  assert.ok(await id('mail-body').evaluate(el=>{
    const css=getComputedStyle(el)
    return css.resize==='none'&&css.fontFamily.includes('serif')&&!css.fontFamily.includes('sans-serif')&&css.borderTopWidth==='0px'
  }))
  await page.setViewportSize({width:375,height:568})
  await page.evaluate(()=>{
    Object.defineProperty(visualViewport,'height',{configurable:true,value:308})
    visualViewport.dispatchEvent(new Event('resize'))
  })
  await id('bar-now').waitFor({state:'hidden'})
  assert.ok(await id('mail-body').evaluate(el=>el.getBoundingClientRect().top+96<=visualViewport.height))
  assert.equal(await id('attach-mail').evaluate(el=>el.getBoundingClientRect().top<50),true)
  await page.evaluate(()=>{
    delete visualViewport.height
    visualViewport.dispatchEvent(new Event('resize'))
  })
  await page.setViewportSize({width:320,height:440})
  await id('bar-now').waitFor()
  await id('mail-note').scrollIntoViewIfNeeded()
  assert.ok((await id('mail-note').boundingBox()).y+(await id('mail-note').boundingBox()).height<=(await id('bar-now').boundingBox()).y)
  assert.ok(await id('mail-to').evaluate(el=>el.getBoundingClientRect().right<=innerWidth-12))
  await page.setViewportSize({width:390,height:844})
  await open('files')
  await open('mail')
  assert.equal(await id('mail-body').inputValue(),'A private reply')
  for(let i=0;i<2;i++){
    const picker=page.waitForEvent('filechooser')
    await id('attach-mail').click()
    await (await picker).setFiles({name:'note.txt',mimeType:'text/plain',buffer:Buffer.from('Note')})
    await id('remove-mail-file1').waitFor()
    if(!i)await id('remove-mail-file1').click()
  }
  await id('save-mail').click()
  await id('body-Mail').filter({hasText:'A private reply'}).waitFor()
  assert.equal(approvals,0)
  await id('mail-drafts').click()
  await id('item-Mail-0').click()
  await id('approval-mail').click()
  await id('approval-requested').waitFor()
  assert.equal(saves,1)
  assert.equal(approvals,1)
  const lost={...responses['/api/email/drafts/draft1'],id:'lost',version_hash:'other',subject:'Lost request'}
  responses['/api/email/drafts/lost']=lost
  responses['/api/email/drafts'].drafts.push(lost)
  await id('mail-drafts').click()
  await id('item-Mail-1').click()
  await id('approval-mail').click()
  await approving.promise
  computer='away'
  await open('files')
  await id('private-changed-Files').waitFor()
  await open('mail')
  await id('private-changed-Mail').click()
  await id('mail-drafts').click()
  await id('item-Mail-1').click()
  await id('approval-unknown').waitFor()
  const accepted=page.waitForResponse(r=>r.url().endsWith('/lost/approval-email'))
  releaseApproval.resolve()
  assert.equal((await accepted).status(),202)
  await id('approval-unknown').waitFor()
  assert.equal(await id('approval-mail').count(),0)
  computer='c'
  await open('mail')
  await id('private-changed-Mail').click()
  await id('mail-drafts').click()
  await id('item-Mail-1').click()
  await id('approval-unknown').waitFor()
  await id('compose-mail').click()
  await id('cancel-mail').click()
  await id('cancel-mail').click()
  await id('approval-unknown').waitFor()
  assert.equal(await id('approval-mail').count(),0)
  assert.equal(approvals,2)
  owner='offline'
  await open('files')
  await id('private-retry-Files').waitFor()
  assert.equal(await id('body-Mail').count(),0)
  owner='first'
  await id('private-retry-Files').click()
  await id('item-Files-0').or(id('item-Files-1')).filter({hasText:'One.md'}).waitFor()
  await open('textures')
  await id('body-Textures').getByTestId('texture-source').waitFor()
  await type(id('frame-Textures').getByTestId('texture-source'),'Local edit')
  computer='second'
  await open('files')
  await id('private-changed-Files').waitFor()
  await open('textures')
  assert.equal(await id('frame-Textures').getByTestId('texture-source').count(),0)
  await id('discard-elsewhere').click()
  await id('discard-elsewhere').click()
  await id('private-changed-Textures').click()
  await id('item-Textures-0').waitFor()
  await open('files')
  assert.equal(await id('body-Mail').count(),0)
  assert.equal(await id('item-Files-0').count(),0)
  await id('private-changed-Files').click()
  await id('item-Files-0').filter({hasText:'Notes'}).waitFor()
  assert.equal(await id('item-Files-2').count(),0)
  await id('item-Files-1').filter({hasText:'Large.md'}).click()
  await id('frame-Files').getByText('Could not open this item.',{exact:false}).waitFor()
  assert.equal(await id('body-Files').count(),0)
  responses['/api/texture/revisions/retry']={revision:{doc_id:'other',revision_id:'r',content:'Wrong body'}}
  await open('notebook')
  await id('private-changed-My notebook').click()
  await id('frame-My notebook').getByText('Could not open this item.',{exact:false}).waitFor()
  assert.equal(await id('body-My notebook').count(),0)
  await open('mail')
  await id('private-changed-Mail').click()
  await id('compose-mail').click()
  await id('mail-to').fill('to@example.invalid')
  await id('mail-body').fill('Old account')
  await id('save-mail').click()
  await saving.promise
  owner='next'
  await open('files')
  await id('item-Files-0').filter({hasText:'Notes'}).waitFor()
  assert.equal(await id('body-Mail').count(),0)
  await open('mail')
  await id('compose-mail').click()
  await id('mail-to').fill('next@example.invalid')
  await id('mail-body').fill('New account')
  assert.equal(await id('save-mail').isDisabled(),true)
  const readback=page.waitForResponse(r=>r.url().endsWith('/drafts/draft1'))
  releaseSave.resolve()
  await readback
  await open('files')
  await open('mail')
  assert.equal(await id('mail-body').inputValue(),'New account')
  assert.equal(await id('save-mail').isEnabled(),true)
  assert.equal(await page.getByText(/Save unconfirmed/).count(),0)
  assert.equal(saves,2)
  assert.equal(approvals,2)
  owner=''
  await open('files')
  await id('private-signin-Files').waitFor()
  assert.equal(await id('body-Mail').count(),0)
  assert.equal(await id('body-Textures').count(),0)
  console.log('ok private windows, folder back, import text, notebook, Texture, plain mail and session boundary')
 }finally{for(const pattern of routes)await page.unroute(pattern,handle)}
}

export async function mailFolderCheck(page){
 const id=name=>page.getByTestId(name)
 const sent=await id('mail-sent').elementHandle()
 await page.waitForFunction(()=>document.querySelector('[data-testid=item-Mail-0]')?.hasAttribute('data-rothko'))
 const pattern='**/api/email/messages?folder=sent&**'
 let resume
 const gate=new Promise(resolve=>{resume=resolve})
 const hold=async route=>{await gate;await route.fulfill({status:503,json:{}})}
 await page.route(pattern,hold)
 try{
   const request=page.waitForRequest(pattern)
   await id('mail-sent').click()
   await request
   assert.ok(await sent.evaluate(el=>el.isConnected && el.getAttribute('aria-pressed')==='true'),'Sent stays mounted and selected during load')
   assert.equal(await id('mail-filter').count(),0)
   assert.equal(await id('item-Mail-0').count(),0)
   resume()
   await page.getByText('Could not open this item.',{exact:false}).waitFor()
   assert.ok(await sent.evaluate(el=>el.isConnected),'folder navigation survives a failed read')
   await id('mail-inbox').click()
   await id('item-Mail-0').waitFor()
   const first=await id('item-Mail-0').elementHandle()
   await id('mail-inbox').click()
   assert.ok(await first.evaluate(el=>el.isConnected),'selected Inbox keeps its rows')
   await first.dispose()
 }finally{
   resume()
   await page.unroute(pattern,hold)
   await sent.dispose()
 }
}
