import {test,expect} from 'bun:test'
import {packDesktop,unpackDesktop} from './desktop.ts'
const visit=(area:string,slot=0,key='',owner='a',computer='c')=>({
 area,slot,address:slot?'document-'+slot:area,owner,computer,trail:key?[key]:[],generation:1,label:'Private title'
})
const visits=[visit('Mail',0,'message:private'),visit('Files',0,'file:/Secret.pdf'),visit('Textures',3,'doc:abc'),visit('Textures',4,'new:'),visit('Textures',5,'doc:abc'),visit('Textures',6,'doc:other','b'),visit('Textures',7,'doc:away','a','d'),visit('Takes')]
const raw=packDesktop('a','c',visits,['Files','document-3','home','Mail','Choir Desk'],['Files','Takes','Mail'],true)
test('only scoped, reopenable addresses and document ids, no content or active actions',()=>{
 expect(raw).not.toMatch(/Private|private|Secret|Takes|new:|other|away/)
 const saved=unpackDesktop(raw,'a')
 expect(saved.visits.map(v=>v.address)).toEqual(['Mail','Files','document-3'])
 expect(saved.visits.map(v=>v.trail)).toEqual([[],[],['doc:abc']])
 expect(saved.serial).toBe(3)
 expect(saved.order).toEqual(['Files','document-3','home','Mail','Choir Desk'])
 expect(saved.minimized).toEqual(['Files','Mail'])
 expect(saved.desk).toBe(true)
})
test('wrong listener, missing identity, malformed or mutated layout never supplies visits',()=>{
 for(const text of ['',raw,'{}','[',raw.repeat(1000)])expect(unpackDesktop(text,'b').visits).toEqual([])
 expect(packDesktop('','',visits,[],[],true)).toBe('')
 const crafted=JSON.parse(raw)
 crafted.visits=[{area:'Mail',slot:0,trail:['draft:123']},{area:'Textures',slot:77,doc:'../bad'},{area:'Computers',slot:0}]
 const saved=unpackDesktop(JSON.stringify(crafted),'a')
 expect(saved.visits.every(v=>v.area==='Mail'&&!v.trail.length)).toBe(true)
})
test('Desk and route layout need no private computer, including signed out',()=>{
 for(const owner of ['a','']){
   const desk=unpackDesktop(packDesktop(owner,'',[],['home','Choir Desk'],[],true),owner)
   expect(desk.desk).toBe(true)
   expect(desk.visits).toEqual([])
   const route=unpackDesktop(packDesktop(owner,'',[],['paper','home'],['paper'],false),owner)
   expect(route.order).toEqual(['paper','home'])
   expect(route.minimized).toEqual(['paper'])
   expect(unpackDesktop(JSON.stringify({...route,visits:[{area:'Files',slot:0}]}),owner).visits).toEqual([])
 }
})
test('signed-out Mail does not erase public layout or reopen itself',()=>{
 const gate=visit('Mail',0,'','','')
 const saved=unpackDesktop(packDesktop('','',[gate],['home','Choir Desk','Mail'],['home'],true),'')
 expect(saved.desk).toBe(true)
 expect(saved.order).toEqual(['home','Choir Desk'])
 expect(saved.minimized).toEqual(['home'])
 expect(saved.visits).toEqual([])
})
test('only visible desktop addresses can retain zoom, including a lone maximized Radio',()=>{
 const radio=packDesktop('','',[],['home'],[],false,['home','home','Mail','document-7','Choir Desk'])
 expect(unpackDesktop(radio,'').maximized).toEqual(['home'])
 expect(unpackDesktop(radio,'another').maximized).toEqual([])
 const old=JSON.parse(raw)
 delete old.maximized
 expect(unpackDesktop(JSON.stringify(old),'a').maximized).toEqual([])
 expect(unpackDesktop(JSON.stringify({...old,maximized:['home','document-3','shows','document-4']}),'a').maximized).toEqual(['home','document-3'])
})
