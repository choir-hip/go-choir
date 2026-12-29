// Failure list: headline-only match, dropped open page, duplicate and unsafe
// archive paths, stale delayed query, local matches disappearing on failure.
import {test,expect} from 'bun:test'
import {localPages,archive} from './launcher.ts'
const story={title:'Tonight',dek:'Concert at dusk',section:'Music',entities:[{label:'Cello'}],latest_revision:2,route:{bare:'/pub/texture/dusk',permalink:'/pub/texture/dusk/v2'}}
test('search includes open and recent pages, places, decks and entities',()=>{
 const find=(q:string)=>localPages(q,[{address:'document-2',title:'Concert notes'}],[{address:'pub:/pub/texture/early',title:'Early hour'}],[story])
 expect(find('concert').map(h=>h.address)).toEqual(['document-2','pub:/pub/texture/dusk/v2'])
 expect(localPages('Tonight',[],[],[{...story,latest_revision:3}])).toEqual([])
 expect(find('cello')[0].title).toBe('Tonight')
 expect(find('early')[0].detail).toBe('Recent')
 expect(find('podcasts')[0].title).toBe('Shows')
})
test('archive returns matching passage once, refuses foreign route and cancels older query',async()=>{
 let calls=0
 const get=async(url:string,opts:RequestInit)=>{
   calls++
   expect(opts.credentials).toBe('omit')
   expect(new URL(url).searchParams.get('q')).toBe('long ago')
   const row={route_path:'/pub/texture/a',title:'Old',snippet:'# Old **Music**'}
   return Response.json({results:[row,row,{...row,route_path:'/auth/session'}]})
 }
 const first=archive('long',get,1)
 const second=await archive('long  ago',get,1)
 expect((await first).hits).toEqual([])
 expect(second.hits.map(h=>h.detail)).toEqual(['Music'])
 expect(calls).toBe(1)
 expect((await archive('test',async()=>Response.error(),0)).note).toContain('Could not')
})

test('retired destinations are absent from app search',()=>{
 for(const name of ['Takes','Activity','Library','Computers'])expect(localPages(name,[],[],[])).toEqual([])
})
