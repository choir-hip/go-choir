// Failure list: adapter included, root assets or route writes escape preview,
// silently accepting a changed generator or a second packaging pass.
import { test, expect } from 'bun:test'
import { readFileSync } from 'node:fs'
import { scopedHTML } from './package-web.mjs'
const minimal = `<meta charset="utf-8"><img src="/assets/a.png"><script>import("/exact-modules.a.mjs");import("/exact-app-modules/f/index.mjs");pinned("/exact-pkg/local/autoradio-deck/0123456789ab.mjs");const routeAddress=()=>location.pathname+location.search;history[push?'pushState':'replaceState'](null,'',published?url:url+location.hash)</script>`
test('site assets and history are scoped to root exactly once',()=>{
 const html=scopedHTML(minimal)
 expect(html).toContain('<base href="/">')
 expect(html).toContain('"/assets/a.png"')
 expect(html).toContain('"/exact-app-modules/f/index.mjs"')
 expect(html).toContain('"/exact-pkg/local/autoradio-deck/0123456789ab.mjs"')
 expect(html).not.toContain('"/exact3/')
 expect(()=>scopedHTML(html)).toThrow()
 expect(()=>scopedHTML(minimal.replace('location.pathname','changed'))).toThrow()
})
test('exact-pkg URLs stay at root and legacy /exact3 assets or manifests fail closed',()=>{
 const html=scopedHTML(minimal)
 expect(html).toContain('pinned("/exact-pkg/local/autoradio-deck/0123456789ab.mjs")')
 expect(()=>scopedHTML(minimal.replace('"/exact-pkg/','"/other/'))).toThrow()
 expect(()=>scopedHTML(minimal+`'/exact3/exact-pkg/local/autoradio-deck/a.mjs'`)).toThrow()
 expect(()=>scopedHTML(minimal+'`/exact3/exact-pkg/local/autoradio-deck/a.mjs`')).toThrow()
 expect(()=>scopedHTML(minimal+'<link rel="manifest" href="/app.webmanifest">')).toThrow()
})
test('minimized desktop frames release GPU layers and Ask heights are non-negative',()=>{
 const html=scopedHTML(minimal)
 expect(html).toContain('@media (min-width:840px){[data-testid^="frame-"][inert]{visibility:hidden!important;content-visibility:hidden!important}[data-testid="frame-paper"]:not([inert]) [data-testid="paper-page"]{transform:translateZ(0)}}')
 const contract=readFileSync(new URL('./app.contract',import.meta.url),'utf8')
 expect(contract).toContain('height=(max(0, min(560, (viewport.height - viewport.keyboardHeight) * 0.55)))')
 expect(contract).toContain('max-height=(max(0, expandedAsk ? min(640, (viewport.height - viewport.keyboardHeight) * 0.66) : min(320, (viewport.height - viewport.keyboardHeight) * 0.34)))')
})
test('release builds clean client only',()=>{
 const build=readFileSync(new URL('../../scripts/build-exact3-web',import.meta.url),'utf8')
 expect(build).toContain('Autoradio3/build-web.sh')
 expect(build).not.toContain('stage.ts')
})
test('generated media, reader wasm and mask URLs stay at root and reject legacy /exact3 assets',()=>{
 for(const name of ['$mediaAssets','$imageAssets']){
  expect(scopedHTML(minimal+"'/'+ "+name+"[k]")).toContain("'/'+ "+name+"[k]")
 }
 expect(scopedHTML(minimal+`fetch('/assets/reader.7f509f0b4b56.wasm')`)).toContain(`fetch('/assets/reader.7f509f0b4b56.wasm')`)
 expect(scopedHTML(minimal+`href=\\"/assets/brush/block.78dca05f8f04.png\\"`)).toContain(`href=\\"/assets/brush/block.78dca05f8f04.png\\"`)
 expect(()=>scopedHTML(minimal+"'/exact3/assets/missing.png'")).toThrow()
 expect(()=>scopedHTML(minimal+'<link rel="manifest" href="/app.webmanifest">')).toThrow()
})
test('template mask URLs stay at root and reject legacy /exact3 mask URLs',()=>{
 expect(scopedHTML(minimal+'url(/assets/brush/light.123.png)')).toContain('url(/assets/brush/light.123.png)')
 expect(()=>scopedHTML(minimal+'url( /exact3/assets/brush/light.png)')).toThrow()
})

test('slow-host decision runs before the first application script',()=>{
 const html=scopedHTML(minimal)
 const scripts=html.match(/<script>.*?<\/script>/gs) || []
 expect(scripts).toHaveLength(2)
 const flags=new Set<string>()
 const document={addEventListener(){},documentElement:{setAttribute:(k:string)=>flags.add(k),hasAttribute:(k:string)=>flags.has(k)}}
 const w={navigator:{deviceMemory:4},document,addEventListener(){}} as any
 new Function('window','document',scripts[0].slice(8,-9))(w,document)
 expect(w.choirWeb.slow()).toBe(true)
})

test('the tray receives Exact 2 rise and fade keyframes and timings at staging',()=>{
 const fs=require('node:fs'), path=require('node:path')
 const tmp=fs.mkdtempSync(path.join(require('node:os').tmpdir(),'tray-motion-'))
 try {
  const file=path.join(tmp,'app.contract')
  fs.copyFileSync(path.join(import.meta.dir,'app.contract'),file)
  require('node:child_process').execFileSync('bun',[path.join(import.meta.dir,'theme-data.mjs'),file])
  const staged=fs.readFileSync(file,'utf8')
  const source=fs.readFileSync(path.join(import.meta.dir,'../AutoradioLab/transitions.contract'),'utf8')
  const tray=staged.split('\n').find((line:string)=>line.includes('testId="appearance-menu"'))
  expect(tray).not.toContain('-exact-exit-animation')
  expect(staged).toContain('fadedVisit == trayVisit')
  expect(staged).toContain('every(frame, fallbackFade)')
  expect(staged).toContain('failed(fadedVisit)')
  expect(staged).toContain('trayFirstFrame + (reduced ? 120 : 200)')
  for(const name of ['tRiseIn','tRiseOut','tFadeIn','tFadeOut']){
   const frame=source.split('keyframes '+name+'\n')[1].split('\n')[0]
   expect(staged).toContain('keyframes '+name+':\n'+frame)
   const timing=source.split('"'+name+' ')[1].split('"')[0]
   if(name.startsWith('tFade')){
    const html=scopedHTML(minimal)
    const style=html.slice(0,html.indexOf('<script>'))
    expect(style).toContain('@media(prefers-reduced-motion:no-preference)')
    expect(style).toContain('@starting-style{[data-testid="appearance-menu"]{opacity:0')
    expect(style).toContain('transition:opacity '+timing.replace(' both',''))
    expect(style).toContain('[data-testid="appearance-menu"][inert]{opacity:0')
    expect(tray).toContain('animation=(trayFading ? (reduced ? "tFadeOut')
   }
   expect(tray).toContain('"'+name+' '+timing+'"')
  }
 } finally {fs.rmSync(tmp,{recursive:true,force:true})}
})

test('Web keeps field paint attached to its live box before measurement',()=>{
 const html=scopedHTML(minimal)
 expect(html).toContain('[data-testid="field-contour"]')
 expect(html).toContain('[data-testid="field-contour"]~[data-testid="field-strokes"]')
 for(const axis of ['width','height'])expect(html).toContain(axis+':calc(100% + var(--field-extra))!important')
})
test('the list drag runtime loads at root without /exact3 prefix',()=>{
 expect(scopedHTML(minimal+"import('/exact-motion.abc.mjs')")).toContain("import('/exact-motion.abc.mjs')")
 expect(()=>scopedHTML(minimal+"import('/exact3/exact-motion.abc.mjs')")).toThrow()
})

import { keyboardLayout } from './package-web.mjs'
test('Safari page zoom sets the minimum before focus and leaves pinch zoom alone',()=>{
 const events=new Map<string,Function>()
 let y=0,minimum='',focused=false
 const on=(name:string,fn:Function)=>events.set(name,fn)
 const view={scale:.75,addEventListener:on}
 const doc={documentElement:{style:{setProperty:(_:string,value:string)=>minimum=value}},get activeElement(){return {matches:(selector:string)=>focused&&selector.includes('ask-draft')}},addEventListener:on}
 const win={visualViewport:view,document:doc,addEventListener:on,requestAnimationFrame:(fn:Function)=>fn(),get scrollY(){return y},scrollTo:(_:number,next:number)=>y=next}
 keyboardLayout(win)
 expect(parseFloat(minimum)*.75).toBeGreaterThanOrEqual(16)
 focused=true
 y=98
 events.get('resize')!()
 expect(y).toBe(0)
 view.scale=1.5
 y=55
 events.get('scroll')!()
 expect(y).toBe(55)
 focused=false
 view.scale=1
 events.get('resize')!()
 expect(y).toBe(55)
 expect(minimum).toBe('17px')
})

test('the prompt preserves touch Return, composition, held keys and disabled delivery',()=>{
 let key:Function=()=>{}, clicks=0, coarse=true, disabled=false
 const doc={addEventListener:(name:string,fn:Function)=>{if(name==='keydown')key=fn},
  querySelector:()=>({disabled,click(){clicks++}})}
 keyboardLayout({document:doc,addEventListener(){},matchMedia:()=>({matches:coarse})})
 const press=(options={})=>{
  let prevented=false
  key({key:'Enter',target:{matches:()=>true},preventDefault(){prevented=true},...options})
  return prevented
 }
 expect(press()).toBe(false)
 coarse=false
 expect(press({isComposing:true})).toBe(false)
 expect(press({keyCode:229})).toBe(false)
 expect(press({shiftKey:true})).toBe(false)
 expect(press({repeat:true})).toBe(true)
 disabled=true
 expect(press()).toBe(true)
 expect(clicks).toBe(0)
 disabled=false
 expect(press()).toBe(true)
 expect(clicks).toBe(1)
})

test('Story Viewer keyboard arrows advance prev/next only outside editable fields',()=>{
 let key:Function=()=>{}, prevClicks=0, nextClicks=0, prevDisabled=false, nextDisabled=false
 const makeBtn=(disabled:()=>boolean, hit:()=>void)=>({get disabled(){return disabled()}, closest:()=>null, click:hit})
 const doc={
  addEventListener:(name:string,fn:Function)=>{if(name==='keydown')key=fn},
  querySelector:(sel:string)=>sel.includes('reader-axis-prev')?makeBtn(()=>prevDisabled,()=>prevClicks++):sel.includes('reader-axis-next')?makeBtn(()=>nextDisabled,()=>nextClicks++):null,
 }
 keyboardLayout({document:doc,addEventListener(){},matchMedia:()=>({matches:false})})
 const fire=(k:string, opts:any={})=>{
  let prevented=false
  key({key:k,target:{matches:()=>false,isContentEditable:false},preventDefault(){prevented=true},...opts})
  return prevented
 }
 expect(fire('ArrowRight')).toBe(true)
 expect(nextClicks).toBe(1)
 expect(fire('ArrowLeft')).toBe(true)
 expect(prevClicks).toBe(1)
 expect(fire('ArrowRight',{target:{matches:()=>true,isContentEditable:false}})).toBe(false)
 expect(nextClicks).toBe(1)
 nextDisabled=true
 expect(fire('ArrowRight')).toBe(false)
 expect(nextClicks).toBe(1)
})

test('bookmarks preserve revision identity at root and with legacy /exact3 prefix',()=>{
 const html=scopedHTML(minimal)
 const address=html.split('const routeAddress=')[1].split(';history[')[0]
 const readAt=(prefix:string,path:string)=>Function('location','return ('+address+')()')(new URL('https://choir.news'+prefix+path))
 for(const prefix of ['/','/exact3/']){
  const read=(path:string)=>readAt(prefix,path)
  for(const target of ['pub/texture/東京-1/v4','pub/texture/v2','pub/texture/v2/v2']){
    const expected='/read?page='+encodeURIComponent('/'+target)
    for(const path of [target,target+'/','?page='+encodeURIComponent('/'+target),'#/'+target])expect(read(path)).toBe(expected)
  }
  for(const path of ['recover','signin/email','support','contact','terms','privacy','paper','shows'])expect(read(path+'/#/pub/texture/a')).toBe('/'+path)
  expect(read('contact')).toBe('/contact')
  expect(read('contact/')).toBe('/contact')
  for(const path of ['pub/texture/a/v0','pub/texture/a%2Fv1','pub/texture/%ZZ','pub/texture/a//v2','pub/texture/a/v1/extra'])expect(read(path)).not.toStartWith('/read?')
  expect(read('read?page=%2Fpub%2Ftexture%2Fa')).toBe('/read?page=%2Fpub%2Ftexture%2Fa')
  expect(read('radio')).toBe('/?app=1')
  expect(read('radio/')).toBe('/?app=1')
  expect(read('?app=1')).toBe('/?app=1')
 }
})

test('history writes clean /pub/texture URLs with zero /exact3 prefix',()=>{
 const html=scopedHTML(minimal)
 const expr=html.split("history[push?'pushState':'replaceState'](null,'',")[1].split(')</script>')[0]
 const write=(url:string,published:boolean,hash='')=>Function('url','published','location','return '+expr)(url,published,{hash})
 expect(write('/read?page=%2Fpub%2Ftexture%2Fhello-world%2Fv3',true)).toBe('/pub/texture/hello-world/v3')
 expect(write('/read?page=%2Fpub%2Ftexture%2Fhello-world',true)).toBe('/pub/texture/hello-world')
 expect(write('/read?page=%2Fpub%2Ftexture%2F%E6%9D%B1%E4%BA%AC-1%2Fv4',true)).toBe('/pub/texture/%E6%9D%B1%E4%BA%AC-1/v4')
 expect(write('/read?page=%2Fpub%2Ftexture%2Fhello-world%2Fv2',false,'#sec')).toBe('/pub/texture/hello-world/v2#sec')
 expect(write('/?app=1',true)).toBe('/?app=1')
 expect(write('/paper?section=science',true)).toBe('/paper?section=science')
 expect(write('/',true)).toBe('/')
 expect(write('/read?page=bad',true)).toBe('/read?page=bad')
})

test('Exact app roots accept only known destinations and leave unrelated pages alone',()=>{
 const address=scopedHTML(minimal).split('const routeAddress=')[1].split(';history[')[0]
 const read=(path:string)=>Function('location','return ('+address+')()')(new URL('https://choir.news/'+path))
 for(const key of ['paper','shows','radio','mailbox','file','settings','textures','notebook','imported','choir-desk']){
   const expected=key==='radio'?'/?app=1':key==='paper'||key==='shows'?'/'+key:'/?entry='+key
   for(const path of ['p/'+key,'p/'+key+'/','?page='+key,'?page=/p/'+key,'#/p/'+key])expect(read(path)).toBe(expected)
 }
 for(const path of ['p/mailbox/a','p/file/../../bad','privacy?page=mailbox','p/unknown','recover#/p/mailbox','read?page=shows'])expect(read(path)).not.toStartWith('/?entry=')
})

test('legacy navigation never feeds an unknown route to the renderer',()=>{
 const address=scopedHTML(minimal).split('const routeAddress=')[1].split(';history[')[0]
 const read=(path:string)=>Function('location','return ('+address+')()')(new URL('https://choir.news/'+path))
 for(const name of ['takes','activity','computers'])expect(read('p/'+name)).toBe('/')
 expect(read('p/notebook/topics/x')).toBe('/?entry=notebook')
 expect(read('p/shows/latest')).toBe('/shows?tab=Latest')
 expect(read('p/imported/Notes.epub')).toBe('/?entry=imported&target=file%3A%2FImported%20documents%2FNotes.epub')
 expect(JSON.parse(new URL(read('p/mailbox/thread/m1'),'https://example.invalid').searchParams.get('target')!.slice(7))).toEqual({id:'m1',cursor:'',folder:'inbox'})
 expect(read('p/settings/account')).toBe('/?entry=settings&target=account')
 expect(read('p/paper/section/world')).toBe('/paper?section=world')
 expect(read('p/file/Reports')).toBe('/?entry=file&target=folder%3A%2FReports')
 expect(read('#/p/mailbox/sent')).toBe('/?entry=mailbox&target=sent')
 expect(read('p/texture/notes')).toBe('/?entry=textures&target=doc%3Anotes')
 for(const path of ['not-an-app','p/unknown','p/file/%00','p/texture/%ZZ','pub/texture/invalid/v0'])expect(read(path)).toBe('/')
})
