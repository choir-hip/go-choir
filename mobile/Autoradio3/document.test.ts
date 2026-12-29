import {test,expect} from 'bun:test'
import {makeZip} from '../AutoradioLab/test-epub.ts'
import {readDocument} from './document.ts'
import {workspace} from './workspace.ts'

const docx=makeZip([{name:'word/document.xml',data:'<w:document><w:body><w:p><w:r><w:t>Hello </w:t></w:r><w:del><w:r><w:t>old</w:t></w:r></w:del><w:r><w:t>world</w:t></w:r></w:p><w:p><w:t>Next</w:t></w:p></w:body></w:document>'}])
test('read Word and OpenDocument paragraphs without revision debris',async()=>{
 expect((await readDocument('A.docx',docx)).map(b=>b.text)).toEqual(['Hello world','Next'])
 const odt=makeZip([{name:'content.xml',data:'<office:text><text:h>Chapter</text:h><text:p>One <text:span>&amp; two</text:span></text:p></office:text>'}])
 expect((await readDocument('B.odt',odt)).map(b=>[b.kind,b.text])).toEqual([['h','Chapter'],['paragraph','One & two']])
})
test('read only referenced local slides in presentation order',async()=>{
 const deck=(target:string)=>makeZip([
  {name:'ppt/presentation.xml',data:'<p:sldIdLst><p:sldId id="1" r:id="b"/><p:sldId id="2" r:id="a"/></p:sldIdLst>'},
  {name:'ppt/_rels/presentation.xml.rels',data:'<Relationships><Relationship Id="a" Target="slides/slide1.xml"/><Relationship Id="b" Target="'+target+'"/></Relationships>'},
  ...[1,2,3].map(n=>({name:'ppt/slides/slide'+n+'.xml',data:'<a:p><a:r><a:t>Page '+n+'</a:t></a:r></a:p>'}))
 ])
 expect((await readDocument('Deck.pptx',deck('slides/slide2.xml'))).map(b=>b.text)).toEqual(['Slide 1','Page 2','Slide 2','Page 1'])
 for(const target of ['https://example.invalid/slide2.xml','../slide2.xml'])await expect(readDocument('Deck.pptx',deck(target))).rejects.toThrow()
})
test('HTML is inert prose and archive expansion is bounded',async()=>{
 const html='<head><title>Skip</title></head><h1>Heading</h1><p>Hello <strong>world</strong></p><script>bad()</script><img src="//example.invalid">'
 expect((await readDocument('A.HTML',new TextEncoder().encode(html))).map(b=>b.text)).toEqual(['Heading','Hello world'])
 const big=makeZip([{name:'word/document.xml',data:'x',declaredSize:25000000}])
 await expect(readDocument('A.docx',big)).rejects.toThrow()
})
test('a Word preview is GET-only and scoped through completion',async()=>{
 for(const drift of [false,true]){
  let reads=0
  const run=workspace(async(url,init)=>{
   expect(init?.method??'GET').toBe('GET')
   const path=new URL(String(url)).pathname
   if(path==='/auth/session')return Response.json({authenticated:true,user:{id:++reads>1&&drift?'b':'a'}})
   if(path==='/api/compute/status')return Response.json({computers:[{current:true,computer_id:'c'}]})
   expect(path).toBe('/api/files/A.docx')
   return new Response(docx)
  },'https://choir.news')
  const reading=run('a','c','Files','file:/A.docx')
  if(drift)await expect(reading).rejects.toThrow()
  else expect((await reading).preview[0].text).toBe('Hello world')
 }
})
