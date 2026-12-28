// Failure list: adapter included, root assets or route writes escape preview,
// silently accepting a changed generator or a second packaging pass.
import { test, expect } from 'bun:test'
import { readFileSync } from 'node:fs'
import { scopedHTML } from './package-web.mjs'
const minimal = `<meta charset="utf-8"><img src="/assets/a.png"><script>import("/exact-modules.a.mjs");import("/exact-app-modules/f/index.mjs");const routeAddress=()=>location.pathname+location.search;history[push?'pushState':'replaceState'](null,'',published?url:url+location.hash)</script>`
test('site assets and history are scoped exactly once',()=>{
 const html=scopedHTML(minimal)
 expect(html).toContain('/exact3/assets/a.png')
 expect(html).toContain('/exact3/exact-app-modules/f/index.mjs')
 expect(()=>scopedHTML(html)).toThrow()
 expect(()=>scopedHTML(minimal.replace('location.pathname','changed'))).toThrow()
})
test('release builds clean client only',()=>{
 const build=readFileSync(new URL('../../scripts/build-exact3-web',import.meta.url),'utf8')
 expect(build).toContain('Autoradio3/build-web.sh')
 expect(build).not.toContain('stage.ts')
})
test('generated media and image helpers stay on the preview and unknown asset forms fail closed',()=>{
 for(const name of ['$mediaAssets','$imageAssets']){
  expect(scopedHTML(minimal+"'/'+ "+name+"[k]")).toContain("'/exact3/'+"+name+"[k]")
 }
 expect(()=>scopedHTML(minimal+"'/assets/missing.png'")).toThrow()
 expect(()=>scopedHTML(minimal+'<link rel="manifest" href="/app.webmanifest">')).toThrow()
})
test('template mask URLs stay inside the preview',()=>{
 expect(scopedHTML(minimal+'url(/assets/brush/light.123.png)')).toContain('url(/exact3/assets/brush/light.123.png)')
 expect(()=>scopedHTML(minimal+'url( /assets/brush/light.png)')).toThrow()
})

test('slow-host decision runs before the first application script',()=>{
 const html=scopedHTML(minimal)
 const scripts=html.match(/<script>.*?<\/script>/gs) || []
 expect(scripts).toHaveLength(2)
 const flags=new Set<string>()
 const document={documentElement:{setAttribute:(k:string)=>flags.add(k),hasAttribute:(k:string)=>flags.has(k)}}
 const w={navigator:{deviceMemory:4},document} as any
 new Function('window','document',scripts[0].slice(8,-9))(w,document)
 expect(w.choirWeb.slow()).toBe(true)
})
