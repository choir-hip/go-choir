// Explicit owner actions only. The browser supplies its origin. Web cookies
// and the selected computer are checked separately from document identity.
import {workspace,segment,editorText} from './workspace.ts'
import {withDeadline} from './timeout-host.ts'
import {canon,merge,projectBody} from '../AutoradioLab/texture-body.ts'
function sourceIds(node:any):string[]{
  if(node?.type==='source_ref')return [node.attrs?.source_entity_id]
  return Array.isArray(node?.content)?node.content.flatMap(sourceIds):[]
}
export function writeDocument(request:typeof fetch,origin:string){
  return async(owner:string,computer:string,doc:string,base:string,title:string,words:string)=>{
    const result=(state:string,revision='',id=doc)=>({state,revision,id,title})
    if(!doc && !title.trim()){
      const first=words.trim().split(/[\r\n]/,1)[0].replace(/^#{1,6}\s+/,'').trim()
      title=Array.from(first).slice(0,90).join('')
    }
    if(!owner||!computer||origin!=='https://choir.news'||(!doc&&!title.trim()))return result('invalid')
    function refusal(status:number){
      if(status===400||status===422)return 'invalid'
      if(status===401||status===403)return 'auth'
      if(status===404)return 'gone'
      if(status===413)return 'large'
      if(status===429)return 'busy'
      if(status===409)return doc?'conflict':'invalid'
      return 'unknown'
    }
    const check=()=>workspace(request,origin)(owner,computer,'scope','')
    let attempted=false
    const call=async(path:string,body?:string)=>{
      if(body)attempted=true
      return request(origin+'/api/texture/'+path,{method:body?'POST':'GET',body,credentials:'include',redirect:'error',cache:'no-store',...withDeadline(20000),headers:{'Content-Type':'application/json','X-Choir-Computer':computer}})
    }
    async function read(path:string){
      const reply=await call(path)
      if(reply.status!==200)throw Error('Unavailable')
      return reply.json()
    }
    async function document(id:string){
      const data=await read('documents/'+segment(id))
      const row=data?.document??data
      if(row?.doc_id!==id||row.archived_at||row.owner_id&&row.owner_id!==owner||row.computer_id&&row.computer_id!==computer)throw Error('Document changed')
      return row
    }
    async function revision(id:string){
      const data=await read('revisions/'+segment(id))
      const row=data?.revision??data
      if(row?.doc_id!==doc||row.revision_id!==id||typeof row.content!=='string')throw Error('Revision changed')
      return row
    }
    try{
      await check()
      if(!doc){
        const reply=await call('documents-scoped',JSON.stringify({title:title.trim(),expected_owner:owner,expected_computer:computer}))
        if(reply.status!==201)return result(refusal(reply.status))
        const made=await reply.json()
        if(typeof made?.doc_id!=='string'||made.owner_id!==owner)return result('unknown')
        segment(made.doc_id)
        // A scoped 201 settles creation. A failed GET from here cannot
        // mean an ambiguous revision write until that POST actually starts.
        doc=made.doc_id
        base=''
        attempted=false
        const row=await document(doc)
        await check()
        if(row.title!==title.trim())return result('unknown')
        if(!words.trim())return result('created')
      }
      const row=await document(doc)
      if((row.current_revision_id??'')!==base)return result('conflict')
      const parent=base?await revision(base):{content:''}
      const payload:Record<string,unknown>={idempotency_key:crypto.randomUUID(),expected_owner:owner,expected_computer:computer}
      let content=words.replace(/\r\n?/g,'\n').replace(/\n+$/,'')
      if(parent.owner_literal!==true){
        if(parent.body_doc&&parent.body_doc.schema!=='choir.texture_doc.v1')return result('unsupported')
        // The block matcher sees text nodes. Numbered markers are projected
        // by source_ref nodes, never stored as additional literal text.
        const refs=sourceIds(parent.body_doc?.doc)
        const entities=parent.source_entities??[]
        if(!Array.isArray(entities)||refs.some(id=>!id||!entities.some(e=>e?.source_entity_id===id)))return result('unsupported')
        const cited=entities.length>0
        const markers=/\[\d+\]/g
        if(cited&&JSON.stringify(parent.content.match(markers))!==JSON.stringify(words.match(markers)))return result('unsupported')
        const plain=(text:string)=>cited?text.replace(markers,''):text
        const merged=merge(parent.body_doc??null,plain(editorText(parent)),plain(words))
        if(merged.opaqueEdits)return result('unsupported')
        content=projectBody(merged.body)
        if(cited&&(content!==canon(words)||JSON.stringify(refs)!==JSON.stringify(sourceIds(merged.body.doc))))return result('unsupported')
        payload.body_doc=merged.body
        if(cited)payload.source_entities=entities
        const unused=parent.metadata?.unused_source_entity_ids
        if(Array.isArray(unused)&&unused.length)payload.metadata={unused_source_entity_ids:unused}
      }
      const source=words.replace(/\r\n?/g,'\n').replace(/\n+$/,'')
      if(source!==content && parent.owner_literal!==true){
        if(canon(source)!==content)return result('unsupported')
        payload.metadata={...(payload.metadata??{}),editor_markdown:source}
      }
      payload.content=content
      if(base)payload.parent_revision_id=base
      else payload.expect_empty=true
      if(row.trajectory_id){
        const life=await read('lifecycle/'+segment(row.trajectory_id))
        const version=life?.trajectory?.lifecycle_version
        if(!base||!Number.isSafeInteger(version)||version<=0)return result('conflict')
        payload.expected_lifecycle_version=version
      }
      const body=JSON.stringify(payload)
      if(new TextEncoder().encode(body).length>1048576)return result('large')
      await check()
      const reply=await call('documents/'+segment(doc)+'/revisions',body).catch(()=>null)
      if(reply&&reply.status>=400&&reply.status<500)return result(refusal(reply.status))
      const ack=reply?.status===201?await reply.json():null
      const head=(await document(doc)).current_revision_id
      if(!head||head===base||ack&&(ack.doc_id!==doc||ack.revision_id!==head))return result('unknown')
      const saved=await revision(head)
      await check()
      return (saved.parent_revision_id??'')===base&&saved.content===content&&(source===content||editorText(saved)===source)?result('saved',head):result('unknown')
    }catch{return result(attempted?'unknown':'unavailable')}
  }
}
