// Text previews only. Never execute a document, traverse an external
// relationship, load embedded media, or create an editable copy.
import {Zip,scanTokens,attr,MAX_XML_BYTES,MAX_BLOCKS} from '../AutoradioLab/epub.ts'

export const readableDocument=(path:string)=>/\.(docx|pptx|odt|x?html?)$/i.test(path)
type Part={kind:string,level:number,text:string,href:string}
export async function readDocument(name:string,bytes:Uint8Array):Promise<Part[]>{
  const format=name.split('.').pop()?.toLowerCase()
  if(!readableDocument(name))throw Error('Unsupported document')
  const html=format?.includes('htm')
  const out:Part[]=[]
  const budget={tags:0,imgTags:0}
  const decoder=new TextDecoder('utf-8',{fatal:true})
  let remaining=MAX_XML_BYTES
  function add(text:string,level=0){
    if(!text.trim())return
    if(out.length>=MAX_BLOCKS)throw RangeError('Too many paragraphs')
    out.push({kind:level?'h':'paragraph',level,text:text.trim(),href:''})
  }
  function paragraphs(xml:string){
    let skip='',text='',inText=false,level=0,paragraph=false
    const flush=()=>{add(html?text.replace(/\s+/g,' '):text,level);text='';level=0}
    for(const t of scanTokens(xml,budget)){
      if(skip){
        if('end' in t&&t.end&&t.name===skip)skip=''
        continue
      }
      if('text' in t){
        if(html||paragraph&&(format==='odt'||inText))text+=t.text
        continue
      }
      const n=t.name
      if(!t.end&&!t.self&&['head','del','tracked-changes','annotation','notes','template','iframe'].includes(n)){
        skip=n
        continue
      }
      if(n==='p'||n==='h'||html&&/^(h[1-6]|div|section|li|tr|article|blockquote)$/.test(n)){
        flush()
        paragraph=!t.end&&!t.self
        if(paragraph&&n.startsWith('h'))level=Number(n[1])||2
      }else if(n==='t')inText=!t.end&&!t.self
      else if(n==='pstyle'&&/^heading[1-6]$/i.test(attr(t.full,'val')))level=Number(attr(t.full,'val').slice(-1))
      else if(!t.end&&(n==='br'||n==='line-break'))text+='\n'
      else if(n==='tab'||n==='s'||html&&n==='td')text+=' '
    }
    flush()
  }
  if(html){
    if(bytes.length>remaining)throw RangeError('Large HTML')
    paragraphs(decoder.decode(bytes))
  }else{
    const {zip}=await Zip.parse(bytes)
    async function xml(path:string){
      const entry=zip.find(path)
      if(!entry)throw Error('Missing document part')
      if(entry.size>remaining)throw RangeError('Large document')
      remaining-=entry.size
      return decoder.decode(await zip.read(entry))
    }
    if(format==='pptx'){
      const paths=new Map<string,string>()
      for(const rel of scanTokens(await xml('ppt/_rels/presentation.xml.rels'),budget)){
        if('text' in rel||rel.end||rel.name!=='relationship')continue
        const path=attr(rel.full,'Target')
        if(!/^slides\/slide\d+\.xml$/.test(path)||attr(rel.full,'TargetMode').toLowerCase()==='external')continue
        paths.set(attr(rel.full,'Id'),path)
      }
      let number=0
      for(const slide of scanTokens(await xml('ppt/presentation.xml'),budget)){
        if('text' in slide||slide.end||slide.name!=='sldid')continue
        const id=attr(slide.full,'r:id')
        const path=paths.get(id)
        if(!id||!path)throw Error('Missing slide')
        paths.delete(id)
        add('Slide '+(++number),2)
        paragraphs(await xml('ppt/'+path))
      }
    }else paragraphs(await xml(format==='odt'?'content.xml':'word/document.xml'))
  }
  if(!out.length)throw Error('No text')
  return out
}
