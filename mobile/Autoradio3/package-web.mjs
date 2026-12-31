import { fadeIn, fadeOut, riseIn, riseOut } from './tray-timing.mjs'
// Static Exact emits root-relative URLs. Scope only generated asset addresses
// and history I/O. API endpoints, external links and reader IDs stay intact.
import crypto from 'node:crypto'
import fs from 'node:fs'
import { slowHost } from '../../frontend/src/lib/slow-host.js'
import path from 'node:path'
import {pathToFileURL} from 'node:url'

function verifyScope(text) {
  if (/\.webmanifest\b|rel=["']manifest["']|url\(\s*\/exact3\/assets\/|["'\x60]\\?\/exact3\/(?:assets\/|exact-(?:app-)?modules[./]|exact-pkg\/|exact-motion\.|exact-app\.)/i.test(text))
    throw Error('Unsupported manifest or legacy /exact3 asset scope')
  return text
}
// Safari applies the site's page zoom before deciding whether to enlarge
// a focused input. Exact scrolls content inside its own panes. On iOS the
// outer page can also scroll even after the keyboard resized the layout.
export function keyboardLayout(win) {
  const view=win.visualViewport, doc=win.document
  win.addEventListener('beforeunload',event=>{
    if(!doc.querySelector('[data-testid="writing-unsynced"]'))return
    event.preventDefault()
    event.returnValue=true
  })
  // Preserve desktop Enter to send, with Shift+Enter and phone Return for
  // paragraphs. Let the same Exact action handle every delivery guard.
  // Also support ArrowLeft/ArrowRight in the Story Viewer when not editing.
  doc.addEventListener('keydown',event=>{
    if((event.key==='ArrowLeft'||event.key==='ArrowRight')&&!event.isComposing&&!event.metaKey&&!event.ctrlKey&&!event.altKey&&!event.shiftKey){
      const t=event.target
      const editing=t?.matches?.('input,textarea,select,[contenteditable="true"],[contenteditable=""]')||t?.isContentEditable
      if(!editing){
        const btn=doc.querySelector(event.key==='ArrowLeft'?'[data-testid="reader-axis-prev"]':'[data-testid="reader-axis-next"]')
        if(btn && !btn.disabled && !btn.closest('[inert],[aria-hidden="true"]')){
          event.preventDefault()
          if(!event.repeat)btn.click()
          return
        }
      }
    }
    if(event.key!=='Enter'||event.isComposing||event.keyCode===229||event.shiftKey||event.altKey||
       !event.target?.matches?.('[data-testid="ask-draft"]'))return
    if(win.matchMedia('(pointer:coarse)').matches && !event.ctrlKey && !event.metaKey)return
    const send=doc.querySelector('[data-testid="ask-send"]')
    if(!send)return
    event.preventDefault()
    if(!event.repeat && !send.disabled)send.click()
  })
  doc.addEventListener('click',event=>{
    const el=event.target instanceof Element?event.target.closest('[data-testid="landing-explore"],[data-testid="landing-back"]'):null
    if(!el)return
    const reduced=win.matchMedia?.('(prefers-reduced-motion: reduce)')?.matches
    const behavior=reduced?'auto':'smooth'
    if(el.getAttribute('data-testid')==='landing-explore'){
      doc.getElementById('landing-desktop')?.scrollIntoView({behavior,block:'start'})
    }else{
      doc.getElementById('landing-scroll')?.scrollTo({top:0,behavior})
    }
  },true)
  if(!view)return
  let baseline=view.scale, scheduled=false
  function layout(){
    scheduled=false
    const editing=doc.activeElement?.matches('[data-testid="ask-draft"],[data-testid="texture-source"]')
    if(!editing && view.scale>0){
      baseline=view.scale
      doc.documentElement.style.setProperty('--entry-minimum',Math.max(17,Math.ceil(16/baseline))+'px')
    }else if(editing && Math.abs(view.scale-baseline)<0.01 && win.scrollY>0){
      win.scrollTo(0,0)
    }
  }
  function schedule(){
    if(!scheduled){
      scheduled=true
      win.requestAnimationFrame(layout)
    }
  }
  layout()
  win.addEventListener('load',schedule)
  win.addEventListener('pageshow',schedule)
  win.addEventListener('scroll',schedule,{passive:true})
  doc.addEventListener('focusout',schedule)
  view.addEventListener('resize',schedule)
  view.addEventListener('scroll',schedule)
}

// Read root and legacy bookmarks cleanly. Never reinterpret an account
// fragment as a public navigation request.
function previewAddress(location) {
  const path=(location.pathname.replace(/^\/exact3(?=\/|$)/,'') || '/').replace(/^[/](privacy|terms|support|contact|recover|signin[/]email|paper|shows|read|radio)[/]$/,'/$1')
  if(path==='/radio'){
    const params=new URLSearchParams(location.search)
    params.set('app','1')
    return '/?'+params.toString()
  }
  const root=path==='/'
  const page=root ? new URLSearchParams(location.search).get('page') : ''
  const hash=root && location.hash.startsWith('#/pub/texture/')
  const appPath=root ? (location.hash.startsWith('#/p/') ? location.hash.slice(1) : !hash && page ? (page.startsWith('/') ? page : '/p/'+page) : '') : path
  const app=appPath.match(/^[/]p[/](radio|paper|shows|settings|textures|mailbox|file|imported|notebook|choir-desk)[/]?$/)?.[1]
  if(app)return app==='radio'?'/?app=1':app==='paper'||app==='shows'?'/'+app:'/?entry='+app
  const entry=(area,key)=>'/?entry='+area+(key?'&target='+encodeURIComponent(key):'')
  if(appPath.startsWith('/p/')){
    let tail
    try{tail=decodeURIComponent(appPath.slice(3)).replace(/[/]$/,'')}catch{return '/'}
    if(/[\\\x00-\x1f]/.test(tail)||tail.split('/').some(x=>x==='.'||x==='..'))return '/'
    if(tail==='mail'||tail==='mailbox/inbox')return entry('mailbox')
    if(/^mailbox[/]thread[/][a-z0-9_-]+$/i.test(tail))return entry('mailbox','thread:'+JSON.stringify({id:tail.slice(15),cursor:'',folder:'inbox'}))
    if(/^mailbox[/](message|draft)[/][a-z0-9_-]+$/i.test(tail))return entry('mailbox',tail.slice(8).replace('/',':'))
    if(tail.startsWith('notebook/'))return entry('notebook')
    if(tail.startsWith('imported/'))return entry('imported',(/\.[a-z0-9]+$/i.test(tail)?'file:':'folder:')+'/Imported documents/'+tail.slice(9).replace(/^[/]+/,''))
    if(tail.startsWith('shows/')){
      const tab=['Latest','Podcasts','YouTube','Playlists','Subscriptions'].find(x=>x.toLowerCase()===tail.slice(6).toLowerCase())
      return tab?'/shows?tab='+tab:'/shows'
    }
    if(tail==='library')return entry('imported')
    if(tail==='onboarding')return '/paper?edition=mine'
    if(tail==='paper/front')return '/paper'
    if(/^paper[/]section[/][a-z0-9_-]+$/i.test(tail))return '/paper?section='+tail.split('/')[2]
    if(/^settings[/](account|appearance|voice|root)$/.test(tail))return entry('settings',tail.slice(9))
    if(/^mailbox[/](drafts|sent|quarantine)$/.test(tail))return entry('mailbox',tail.slice(8))
    if(/^(texture|doc|textures)[/][a-z0-9_-]+$/i.test(tail))return entry('textures','doc:'+tail.split('/')[1])
    if(/^file[/].+/.test(tail))return entry('file','folder:/'+tail.slice(5).replace(/^[/]+/,''))
    if(/^(message|draft)[/][a-z0-9_-]+$/i.test(tail))return entry('mailbox',tail.replace('/',':'))
  }
  const raw=hash ? location.hash.slice(1) : root ? page : path
  const match=raw?.match(/^\/pub\/texture\/([^/]+)(\/v[1-9][0-9]{0,8})?\/?$/)
  if(match){
    try {
      const slug=root && !hash ? match[1] : decodeURIComponent(match[1])
      if(/^[\p{L}\p{N}_-]+$/u.test(slug))
        return '/read?page='+encodeURIComponent('/pub/texture/'+slug+(match[2]||''))
    } catch { /* An invalid escape cannot name a publication. */ }
  }
  return root||/^[/](privacy|terms|support|contact|recover|signin[/]email|paper|shows|read)$/.test(path)?path+location.search:'/'
}

function historyAddress(url, published, hash) {
  let out=url
  if(typeof url==='string'&&url.startsWith('/read?')){
    const page=new URLSearchParams(url.slice(6)).get('page')
    const match=page&&page.match(/^\/pub\/texture\/([^/]+)(\/v[1-9][0-9]{0,8})?$/)
    if(match&&/^[\p{L}\p{N}_-]+$/u.test(match[1])){
      out='/pub/texture/'+encodeURIComponent(match[1])+(match[2]||'')
    }
  }
  return out+(published?'':hash)
}

export function scopedHTML(input) {
  function once(text, from, to) {
    const parts=text.split(from)
    if(parts.length!==2) throw Error('Expected one generated '+from)
    return parts.join(to)
  }
  if(input.includes('<base href=')) throw Error('Already scoped')
  let html=once(input,'<meta charset="utf-8">','<meta charset="utf-8"><base href="/">')
  html=once(html,'routeAddress=()=>location.pathname+location.search',
    `routeAddress=()=>(${previewAddress})(location)`)
  html=once(html,"(null,'',published?url:url+location.hash)", `(null,'',(${historyAddress})(url,published,location.hash))`)
  // Exact intercepts same-origin History replacements as in-app links.
  // A host-only fragment scrub on a one-use link page must reach the browser.
  // Exact treats same-document hash pushes as HTML anchors. A legacy
  // bookmark pasted over an already open Radio page is a route change.
  const traverse="if(navigationType!=='traverse'){if(!publishing&&navigationType)pending=null;return;}"
  if(html.includes(traverse))html=once(html,traverse,
    "if(navigationType!=='traverse'&&(publishing||!['push','replace'].includes(navigationType)||(location.pathname!=='/'&&location.pathname!=='/exact3/')||!/^#[/](p|pub[/]texture)[/]/.test(location.hash)||routeAddress()==='/')){if(!publishing&&navigationType)pending=null;return;}")
  const navigation="navigation.addEventListener('navigate',event=>{"
  if(html.includes(navigation))html=once(html,navigation,navigation+
    "if(event.navigationType==='replace'&&location.hash&&['/recover','/signin/email','/exact3/recover','/exact3/signin/email'].includes(location.pathname.replace(/\\/$/,''))&&event.destination.url===location.origin+location.pathname)return;")
  for(const prefix of ['assets/','exact-modules.','exact-app-modules/','exact-pkg/']) {
    if(!html.includes('"/'+prefix)) throw Error('Missing '+prefix)
  }
  // Keep the two translucent stacks on separate compositing layers.
  // Ordinary cards can be thousands of pixels tall and need no extra layer.
  html=once(html,'<base href="/">','<base href="/"><style>[data-testid="mark-glyph"] polygon:nth-of-type(1){fill-opacity:var(--blade-a)}[data-testid="mark-glyph"] polygon:nth-of-type(2){fill-opacity:var(--blade-b)}[data-testid="mark-glyph"] polygon:nth-of-type(3){fill-opacity:var(--blade-c)}[data-testid="veil-bar"],[data-testid="veil-launcher-layer"]{will-change:opacity}[data-testid="field-strokes"]{clip-path:var(--wash)}:is([data-testid="field-strokes"],[data-testid="page-field"])>svg{--exact-mask-size:100% 100%!important;background-color:currentColor}</style>')
  // Run the same standalone detector as Exact 2 before fieldTier is cached.
  const masks=['pigment','light','dark'].map(name=>fs.readFileSync(new URL('../AutoradioLab/assets/brush/'+name+'.png',import.meta.url),'base64'))
  const detect=slowHost.toString()
  if(/<\/script/i.test(detect)) throw Error('Unsafe inline detector')
  html=once(html,'<base href="/">',`<base href="/"><script>(${detect})(window);window.choirWeb={masks:${JSON.stringify(masks)},slow:()=>document.documentElement.hasAttribute('data-slow')};(${keyboardLayout.toString()})(window)</script>`)
  // Match FieldGround while the observer is still measuring the new box.
  html=once(html,'<base href="/">',`<base href="/"><style>
[data-testid="launcher-scroll"],[data-testid="launcher-pages"],[data-testid="launcher-dock"],[data-testid="radio-page"],[data-testid="radio-axis-view"],[data-testid="reader-page"]{overscroll-behavior-x:none}
[data-testid="app-shell"][aria-hidden="true"],[data-testid="app-main"][aria-hidden="true"],[data-testid="bottom-overlay"][aria-hidden="true"],[data-testid="radio-loading"][aria-hidden="false"]~[data-testid="radio-page"]{display:none!important}
[data-testid="radio-page"]{scroll-padding-bottom:var(--radio-clear)}
#radio-panes{scroll-behavior:var(--panes-scroll)}
[data-testid="reader-page"]{user-select:text}
[data-testid^="reader-block-"],[data-testid="reader-content"],[data-testid="typed-prose"],[data-testid^="story-layout-"],[data-testid^="reader-related-"],[data-testid^="reader-reference-"]{hyphens:auto;-webkit-hyphens:auto}
[data-testid^="reader-cite-"],[data-testid="typed-citation"],[data-testid="typed-citation-plain"]{vertical-align:super!important;font-size:.68em!important;line-height:0!important;white-space:nowrap!important;hyphens:none!important;-webkit-hyphens:none!important;font-variant-numeric:lining-nums;padding:.2em .18em}
[data-testid^="reader-cite-"],[data-testid="typed-citation"]{cursor:pointer}
@media(min-width:840px){[data-testid="desk-scroll"],[data-testid="workspace-scroll"]{overflow-y:auto!important}}
 /* Keep phone input text at its authored size, without restricting page zoom. */
[data-testid="theme-root"] :is(input,textarea):not([data-testid="texture-source"]):not([data-testid="mail-body"]){font-size:max(var(--entry-minimum,17px),1rem)!important;font-family:system-ui,sans-serif!important}
[data-testid="theme-root"] [data-testid="texture-source"]{font-size:max(var(--entry-minimum,17px),18px)!important;outline:none;caret-color:var(--focus-ink);overflow-wrap:anywhere}
[data-testid="paper-sections"] [aria-pressed="true"]{font-weight:650;text-decoration:underline;text-underline-offset:6px}
[data-testid="theme-root"] :focus-visible:not([data-testid="texture-source"]){outline:2px solid var(--focus-ink);outline-offset:2px}
[data-testid="theme-root"] textarea[data-testid="ask-draft"]{field-sizing:content;resize:none;overflow-y:auto;overflow-wrap:anywhere;scrollbar-width:none}
[data-testid="theme-root"] [data-testid="ask-draft"]:focus{outline:none;background:color-mix(in srgb,var(--focus-ink) 7%,transparent)!important}
[data-testid="theme-root"] [data-testid="mail-body"]{resize:none;caret-color:var(--focus-ink);font-size:max(var(--entry-minimum,17px),18px)!important}
[data-testid="theme-root"] :is([data-testid="mail-body"],[data-testid="mail-to"],[data-testid="mail-subject"]):focus{outline:none;caret-color:var(--focus-ink)}
/* Source colors depend on the cited text. The shared generator supplies
   only computed hex colors, never arbitrary author CSS. SourcePaintedField
   preserves exact per-coat opacity on each coat's <svg>. */
[data-testid="source-paint"] [data-testid="coat-body"]{fill:var(--field-body)!important}
[data-testid="source-paint"] [data-testid="coat-undercoat"]{fill:var(--field-under)!important}
[data-testid="source-paint"] [data-testid="coat-halo"]{fill:var(--field-halo)!important}
/* Vertical list edge scrolling must not advance the horizontal Heard pager. */
/* The virtual collection already spans all rows. Let its outer coats reach the pane fade. */
[data-testid="radio-next-list"]{overflow:visible!important}
[data-testid="radio-axis-view"]{mask-image:linear-gradient(to bottom,transparent,#000 12px,#000 calc(100% - 12px),transparent)}
[data-testid="radio-axis-view"]:has([data-reorderfor][aria-pressed="true"]){overflow-x:hidden!important}
[data-testid="library-title"]{display:block!important;white-space:nowrap;text-overflow:ellipsis}
[data-testid="paper-edition"]{container-type:inline-size;position:relative}
@media(min-width:840px){
  [data-testid="paper-mast"]{position:absolute;top:0;right:0;width:auto!important}
  [data-testid="paper-sections"]{width:calc(100% - 64px)!important}
}
[data-testid="theme-root"] [data-testid="paper-radio"]:focus-visible{outline:none;text-decoration:underline;text-underline-offset:5px}
@container (min-width:640px){
  [data-testid="paper-stories"]{display:grid!important;grid-template-columns:repeat(2,minmax(0,1fr));column-gap:0!important}
  [data-testid="paper-story-0"]{grid-column:1/-1}
}
@container (min-width:760px){
  [data-testid="story-layout-0"]:has([data-testid="paper-figure-0"]){display:grid!important;grid-template-columns:minmax(0,1fr) 40%;column-gap:24px!important;align-content:center;grid-template-rows:auto auto}
  [data-testid="paper-figure-0"]{grid-column:2;grid-row:1/3;align-self:center}
  [data-testid="story-layout-0"]>:first-child{align-self:end}
}
@container (min-width:980px){
  [data-testid="paper-stories"]:has([data-testid="paper-story-3"]){grid-template-columns:repeat(3,minmax(0,1fr))}
}
/* Feather the moving page beneath the title. The glaze cannot intercept clicks. */
[data-testid="window-title"]{text-shadow:0 0 4px var(--window-paper)}
[data-testid="window-title"]::before{content:"";position:absolute;inset:0 0 -14px;z-index:-1;pointer-events:none;background:color-mix(in srgb,var(--window-paper) 82%,transparent);-webkit-backdrop-filter:blur(6px);backdrop-filter:blur(6px);mask-image:linear-gradient(#000 25px,#000c 32px,#0003 46px,transparent)}
[data-testid="window-title"] button:hover svg{filter:brightness(1.15)}
[data-testid^="frame-"]:has(>[data-testid="window-title"]) :is([data-testid="settings-page"],[data-testid="paper-page"],[data-testid="reader-page"],[data-testid="shows-page"],[data-testid="radio-page"],[data-testid="workspace-scroll"],[data-testid="desk-scroll"]){scroll-padding-top:46px}
/* Desktop lists scroll their tools with the content. Editors and media retain their own viewport. */
[data-testid="window-title"]~* [data-testid="workspace-scroll"]:first-child:has([data-testid="workspace-list"]){margin-top:-48px;padding-top:48px}
[data-testid="window-title"]~* :is([data-testid="workspace-list"],[data-testid="desk-reading"]){flex:none!important;overflow:visible!important}
[data-testid="window-title"]~* [data-testid="workspace-scroll"]:has([data-testid="workspace-list"])>*{flex-shrink:0}
[data-testid^="frame-"]{z-index:var(--frame-depth)!important}
[data-testid="typed-prose"]>*,[data-testid="file-prose"] *,[data-testid^="reader-block-"]>*{display:inline!important;font-family:inherit;white-space:pre-wrap}
/* Full ground, including the projection outside the content box. A
   zero-width fill paints beneath native inputs as well as Exact rows. */
[data-testid="video-slot"]{aspect-ratio:16/9;flex-shrink:0}
[data-testid="launcher-dock"]{mask-image:linear-gradient(to right,transparent,#000 12px,#000 calc(100% - 22px),transparent);scroll-padding-inline:18px}

[data-testid="launcher-dock"]>div>div{scroll-snap-align:start}
[data-rothko]{background:transparent!important;border-image:var(--control-image) 0 fill / 0 / var(--control-outset) stretch!important;border-color:transparent!important;border-radius:0!important;box-shadow:none!important}
[data-rothko]:focus-visible{outline:2px solid currentColor;outline-offset:-3px}
[data-testid="field-contour"],[data-testid="field-contour"]~[data-testid="field-strokes"]{
 width:calc(100% + var(--field-extra))!important;
 height:calc(100% + var(--field-extra))!important;
}
/* Release GPU layers for frames covered by Paper or Reader on mobile, for Paper covered by Settings,
   and for minimized desktop frames while preserving DOM, scroll state, and live Settings preview of Radio. */
[data-testid="app-main"]:has(:is([data-testid="frame-paper"],[data-testid="frame-reader"]):not([inert])) [data-testid^="frame-"][inert] :is([data-testid="field-contour"],[data-testid="field-strokes"]),
[data-testid="app-main"]:has([data-testid="frame-Settings"]:not([inert])) [data-testid="frame-paper"][inert] :is([data-testid="field-contour"],[data-testid="field-strokes"]){display:none!important}
@media (min-width:840px){[data-testid^="frame-"][inert]{visibility:hidden!important;content-visibility:hidden!important}[data-testid="frame-paper"]:not([inert]) [data-testid="paper-page"]{transform:translateZ(0)}}
/* Keep brushTiles' excess and seeded origins until measurement catches up. */
[data-testid="field-contour"]~[data-testid="field-strokes"]>svg:first-child{
 min-width:calc(100% + var(--pigment-x));min-height:calc(100% + var(--pigment-y))
}
[data-testid="field-contour"]~[data-testid="field-strokes"]>svg:not(:first-child){
 min-width:calc(100% + var(--grain-x));min-height:calc(100% + var(--grain-y))
}
[data-testid="public-landing"]{container-type:inline-size}
[data-testid="landing-edition"]{container-type:inline-size}
[data-testid="landing-edition"] [data-testid^="landing-story-"] :is(span,p,div){hyphens:auto;-webkit-hyphens:auto}
@container (min-width:680px){
  [data-testid="landing-top-grid"]{display:grid!important;grid-template-columns:repeat(2,minmax(0,1fr));gap:18px!important}
}
@container (min-width:760px){
  [data-testid="landing-lead-body"]:has([data-testid="landing-lead-art"]){display:grid!important;grid-template-columns:minmax(0,1fr) 42%;column-gap:24px!important;align-items:center}
}
</style>`)
  // Seed only a newly mounted sheet. A reversal keeps the presented alpha.
  const tray='[data-testid="appearance-menu"]'
  const moving='html:not([data-slow]) '+tray
  html=once(html,'<base href="/">',`<base href="/"><style>
${tray}{animation:none!important;opacity:1;transition:${fadeIn.transition}}
${tray}[inert]{opacity:0;transition:${fadeOut.transition}}
/* Leave the restored notice and player in flow. Anchor the retiring
   sheet at the open player height (76), stack gap (12) and safe inset. */
${tray}[inert]{position:absolute!important;left:10px;right:10px;width:auto!important;bottom:calc(88px + max(10px, env(safe-area-inset-bottom) - 20px));pointer-events:none!important}
@starting-style{${tray}{opacity:0}}
@media(prefers-reduced-motion:no-preference){
${moving}{translate:0 0;transition-property:opacity,translate;transition-duration:${riseIn.ms}ms;transition-timing-function:${riseIn.curve}}
${moving}[inert]{translate:${riseOut.offset};transition-duration:${riseOut.ms}ms;transition-timing-function:${riseOut.curve}}
@starting-style{${moving}{opacity:0;translate:${riseIn.offset}}}
}
</style>`)
  return verifyScope(html)
}
export function externalizeRuntimeScript(html, dir, files) {
  const lower = html.toLowerCase()
  const isTagBoundary = ch => ch === '>' || ch === '/' || ch === ' ' || ch === '\t' || ch === '\r' || ch === '\n' || ch === '\f'
  let out = ''
  let pos = 0
  while (pos < html.length) {
    const start = lower.indexOf('<script', pos)
    if (start < 0) {
      out += html.slice(pos)
      break
    }
    const tagNameEnd = start + 7
    if (tagNameEnd >= html.length || !isTagBoundary(lower[tagNameEnd])) {
      out += html.slice(pos, tagNameEnd)
      pos = tagNameEnd
      continue
    }
    // Scan the opening <script ...> tag while skipping quoted attribute values.
    let i = tagNameEnd
    let quote = ''
    while (i < html.length) {
      const ch = html[i]
      if (quote) {
        if (ch === quote) quote = ''
      } else if (ch === '"' || ch === "'") {
        quote = ch
      } else if (ch === '>') {
        break
      }
      i++
    }
    if (i >= html.length) {
      out += html.slice(pos)
      break
    }
    const openEnd = i + 1
    const attrs = html.slice(tagNameEnd, i).trim()
    // Jump directly to the matching closing </script...> tag (case-insensitive)
    // so any literal "<script>" inside JS strings or comments is skipped safely.
    let closeStart = -1
    let closeEnd = -1
    let search = openEnd
    while (search < lower.length) {
      const idx = lower.indexOf('</script', search)
      if (idx < 0) break
      const after = lower[idx + 8]
      if (after === undefined || isTagBoundary(after)) {
        const gt = lower.indexOf('>', idx + 8)
        if (gt >= 0) {
          closeStart = idx
          closeEnd = gt + 1
        }
        break
      }
      search = idx + 8
    }
    if (closeStart < 0) {
      out += html.slice(pos)
      break
    }
    const body = html.slice(openEnd, closeStart)
    if (attrs === '' && body.length > 100_000) {
      const hash = crypto.createHash('sha256').update(body, 'utf8').digest('hex').slice(0, 12)
      const asset = `exact-app.${hash}.js`
      if (!files[asset]) {
        fs.writeFileSync(path.join(dir, asset), body)
        files[asset] = asset
      }
      out += html.slice(pos, start) + `<script src="/${asset}"></script>`
    } else {
      out += html.slice(pos, closeEnd)
    }
    pos = closeEnd
  }
  return out
}

if(process.argv[1] && import.meta.url===pathToFileURL(process.argv[1]).href) {
  const [, ,dir,commit]=process.argv
  if(!/^[a-f0-9]{40}$/.test(commit)) throw Error('Missing build commit')
  const files={}
  for(const f of fs.readdirSync(dir,{recursive:true})) {
    if(!fs.statSync(path.join(dir,f)).isFile()) continue
    if(f.endsWith('.html')) {
      const name=path.join(dir,f)
      if(f==='404.html'){fs.unlinkSync(name);continue}
      fs.writeFileSync(name,externalizeRuntimeScript(scopedHTML(fs.readFileSync(name,'utf8')),dir,files))
    } else if(f!=='routes.json') {
      if(/\.webmanifest$|(?:^|\/)manifest(?:\.[a-f0-9]+)?\.json$/i.test(f)) throw Error('Unsupported install manifest '+f)
      if(f.endsWith('.mjs')) verifyScope(fs.readFileSync(path.join(dir,f),'utf8'))
      if(!/[./][0-9a-f]{12}(?:[0-9a-f]{52})?[./]/.test(f)) throw Error('Unknown asset '+f)
      files[f]=f
    }
  }
  fs.copyFileSync(path.join(dir,'index.html'),path.join(dir,'shell.html'))
  fs.writeFileSync(path.join(dir,'routes.json'),JSON.stringify({base:'/',files}))
  fs.writeFileSync(path.join(dir,'app.version.json'),JSON.stringify({commit,client:'Autoradio3'})+'\n')
}
