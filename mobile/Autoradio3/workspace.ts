import {decodeSubscriptions} from '../AutoradioLab/podcast-model.ts'
import {parseLearning,outcomeWords,heardOf} from '../AutoradioLab/learning-model.ts'
import {groupSkills,SLUG_RE,parseMacro} from '../AutoradioLab/skill-model.ts'
import {validDesk} from './ask.ts'
import {documentPanels,tablePanel,type Panel} from './desk.ts'
import {withDeadline} from './timeout-host.ts'
import {canon} from '../AutoradioLab/texture-body.ts'

// The server projects text and citations, omitting inline Markdown marks
// and link destinations. Never let stale metadata replace different prose.
export function editorText(revision:{content:string,metadata?:{editor_markdown?:unknown}}){
  const source=revision.metadata?.editor_markdown
  return typeof source==='string' && source.length<=1048576 && canon(source)===revision.content ? source : revision.content
}
import {readableDocument,readDocument} from './document.ts'
import {parseEpub,EpubError,type EpubImage} from '../AutoradioLab/epub.ts'
import {shelf} from './library.ts'
import {takesOf,mineOf,blocksOf} from '../AutoradioLab/takes-model.ts'
import {computerPage} from './computer.ts'
import {publicationRoute} from './publication-route.ts'
import {items as activityItems} from '../AutoradioLab/activity-model.ts'
import {safeFilename} from '../AutoradioLab/mail-model.ts'
import {MEMORY_MAX,parseCsv,withoutPartialUTF8,encodePath,join,kindOf,maxBytes,normalize,nameOf,validName,sizeLabel,standardCompare,parseDate,kindLabel,dateLabel} from '../AutoradioLab/files-model.ts'
import {parseDraft,addressOnly,replySubject,blocks,from,parseList,parseDetail,threadOf,threadRows,longDate,shortDate,isUnread} from '../AutoradioLab/mail-model.ts'

import {mdBlocks,inlineParts} from '../AutoradioLab/reader-markdown.ts'

type Preview={slot?:string,runs?:{text:string,href:string}[],kind:string,text:string,level:number,href:string}
function markdown(source:string):Preview[]{
  const output:Preview[]=[]
  for(const block of mdBlocks(source)){
    const {kind,level}=block
    const parts=kind==='code'?[]:inlineParts(block.text,'p')
    const runs=parts.map(part=>{
      if(part.kind==='link'){
        try{
          const url=new URL(part.href)
          if(url.protocol==='https:'&&!url.username&&!url.password)return {text:part.text,href:url.href}
        }catch{/* Preserve the label as text. */}
      }
      return {text:part.text,href:''}
    })
    if(block.marker)runs.unshift({text:block.marker.trimEnd()+' ',href:''})
    const text=kind==='code'?block.text:kind==='table'?block.rows.map(row=>row.join('  |  ')).join('\n'):runs.map(p=>p.text).join('')
    output.push({kind,level,text,href:'',runs:kind!=='table'&&runs.some(p=>p.href)?runs:[]})
  }
  return output
}
type Item={canCopy?:boolean,bytes?:number,modified?:number,format?:string,terms?:string,attached?:boolean,key:string,title:string,detail:string,snippet?:string,stamp?:string,unread?:boolean}
type Page={hasOriginal?:boolean,unreadCount?:number,structured:boolean,panels:Panel[],envelope?:string,reply:string,subject:string,approval:string,thread:string,doc:string,base:string,preview:Preview[],computer:string,title:string,body:string,rows:Item[],more:string}
const origin='https://choir.news'
const refusal=():never=>{throw Error('Could not verify this item')}
export function segment(id:string){
  if(!id||id==='.'||id==='..'||/[\\/\0]/.test(id))refusal()
  return encodeURIComponent(id)
}
export async function originalBytes(response:Response,limit:number){
  const reader=response.body?.getReader()
  if(!reader)return refusal()
  try{
    if(response.status!==200)return refusal()
    if(Number(response.headers.get('content-length'))>limit)throw new RangeError('File too large')
    const chunks:Uint8Array[]=[]
    let size=0
    for(;;){
      const {value,done}=await reader.read()
      if(done)break
      size+=value.byteLength
      if(size>limit)throw new RangeError('File too large')
      chunks.push(value)
    }
    const bytes=new Uint8Array(size)
    let offset=0
    for(const chunk of chunks){bytes.set(chunk,offset);offset+=chunk.byteLength}
    return bytes
  }catch(error){await reader.cancel().catch(()=>{});throw error}
  finally{reader.releaseLock()}
}

async function readText(response:Response,limit:number){
  const reader=response.body?.getReader()
  if(!reader)return refusal()
  const decoder=new TextDecoder('utf-8',{fatal:true})
  try{
    if(Number(response.headers.get('content-length'))>limit)refusal()
    let bytes=0,text=''
    for(;;){
      const {done,value}=await reader.read()
      if(done)return text+decoder.decode()
      if((bytes+=value.length)>limit)refusal()
      text+=decoder.decode(value,{stream:true})
    }
  }catch(error){await reader.cancel().catch(()=>{});throw error}
  finally{reader.releaseLock()}
}
export type Plate={alt:string,image:EpubImage}
export function workspace(request:typeof fetch,browserOrigin:string,illustrate?:(plates:Plate[])=>string[],original?:(html:string)=>void){
  return async function load(owner:string,expected:string,area:string,key:string):Promise<Page>{
    if(browserOrigin!==origin||!owner)return refusal()
    let computer=''
    async function get(path:string){
      const headers:Record<string,string>={accept:'application/json'}
      if(path!=='/auth/session'&&path!=='/api/compute/status'){
        if(!computer)return refusal()
        headers['X-Choir-Computer']=computer
      }
      const response=await request(origin+path,{credentials:'include',cache:'no-store',redirect:'error',headers,...withDeadline(15000)})
      if(response.status===404&&area==='Imported documents'&&!key&&path==='/api/files/Imported%20documents')return Response.json([])
      if(!response.ok)return refusal()
      return response
    }
    const json=async(path:string)=>(await get(path)).json()
    async function verify(){
      const s=await json('/auth/session')
      if(s?.authenticated!==true||s.user?.id!==owner)refusal()
      const status=await json('/api/compute/status')
      const list=Array.isArray(status?.computers)?status.computers.filter((c:{kind?:string,computer_id?:string})=>(c?.kind??'interactive')==='interactive'&&typeof c?.computer_id==='string'&&c.computer_id):[]
      const id=(list.find((c:{current?:boolean})=>c.current===true)??list[0])?.computer_id
      if(!id||expected&&expected!==id||computer&&computer!==id)refusal()
      computer=id
    }
    await verify()
    let formatted=""
    const illustrations:Plate[]=[]
    const result:Page={structured:false,panels:[],reply:'',subject:'',approval:'',thread:'',doc:'',base:'',preview:[],computer,title:area,body:'',rows:[],more:''}
    if(area==='scope')return result
    if(area==='Podcasts'&&!key){
      // The guest returns types.PodcastSubscription.owner_id. The legacy
      // frontend package example omits it and cannot establish row ownership.
      const data=await json('/api/podcast/subscriptions?limit=200')
      const rows=data?.subscriptions
      if(rows!==null&&(!Array.isArray(rows)||rows.some(row=>row?.owner_id!==owner)))return refusal()
      for(const show of decodeSubscriptions(data)){
        const url=new URL(show.feedURL)
        if(url.protocol==='https:'&&!url.username&&!url.password)
          result.rows.push({key:url.href,title:show.title,detail:show.author})
      }
      await verify()
      return result
    }
    if(area==='Computers'){
      const current=await computerPage(request,browserOrigin,owner,computer)
      result.body='Your computer is '+current.state+'.\n'+current.detail
      if(current.wake)result.rows.push({key:'wake',title:'Wake current computer',detail:''})
      if(current.available)result.rows.push({key:'update',title:'Restart to update',detail:''})
      return result
    }
    async function texture(id:string,snapshot=""){
      const data=await json('/api/texture/documents/'+segment(id))
      const doc=data?.document??data
      if(doc?.doc_id!==id||doc.archived_at||doc.owner_id&&doc.owner_id!==owner||doc.computer_id&&doc.computer_id!==computer)return refusal()
      if(!snapshot){
        result.doc=id
        result.base=doc.current_revision_id??''
        result.title=doc.title||area
        if(!result.base)return
      }
      const revision=snapshot||doc.current_revision_id
      const current=await json('/api/texture/revisions/'+segment(revision))
      const rev=current?.revision??current
      if(rev?.doc_id!==id||rev.revision_id!==revision||typeof rev.content!=='string')return refusal()
      const version=Number.isSafeInteger(rev.version_number)?' · v'+rev.version_number:''
      result.title=(doc.title||area)+version+(snapshot?' · Historical copy':'')
      const parent=rev.parent_revision_id
      if(typeof parent==='string'&&parent&&parent!==revision){
        segment(parent)
        result.rows.push({key:'revision:'+JSON.stringify([id,parent]),title:'Previous revision',detail:rev.created_at||''})
      }
      if(rev.body_doc && rev.body_doc.schema!=='choir.texture_doc.v1'){
        result.structured=true
        result.panels=documentPanels(rev.body_doc.schema,rev.body_doc.doc?.content,false,rev.source_entities)
        if(!result.panels.length)result.body=rev.content
        return
      }
      result.body=editorText(rev)
      result.preview=markdown(result.body)
    }
    const cursor=key.startsWith('cursor:')?'&cursor='+encodeURIComponent(key.slice(7)):''
    const copy=(area==='Files'||area==='Imported documents')&&key.startsWith('copy:')
    if(copy||((area==='Textures'||area==='My notebook'||area==='Activity')&&key.startsWith('revision:'))){
      if(copy)key='revision:'+key.slice(5)
      const pair=JSON.parse(key.slice(9))
      if(!Array.isArray(pair)||pair.length!==2||pair.some(value=>typeof value!=='string'||!value))return refusal()
      await texture(pair[0],pair[1])
      if(copy){
        if(!result.body.trim())return refusal()
        result.title=result.title.replace(' · Historical copy',' · Texture copy')
        result.rows=[]
      }
    }else if(area==='My notebook'&&(key==='score'||key.startsWith('score:'))){
      const params=key==='score'?['','']:JSON.parse(key.slice(6))
      if(!Array.isArray(params)||params.length!==2||params.some(v=>typeof v!=='string'))return refusal()
      const [line,after]=params
      const pageKey=(ref:string,cursor:string)=>'score:'+JSON.stringify([ref,cursor])
      const data=await json('/api/autoradio/learning?limit=200'+(line?'&line='+encodeURIComponent(line):'')+(after?'&after='+encodeURIComponent(after):''))
      const read=parseLearning(data)
      if(!read||!Number.isSafeInteger(data?.scorecard?.settled)||!Number.isSafeInteger(data.scorecard.open))return refusal()
      const card=read.card
      if(card.settled<0||card.open<0||card.settled>0&&(!Number.isSafeInteger(data.scorecard.heard_through)||card.heardThrough<0||card.heardThrough>card.settled))return refusal()
      const lines:{ref:string,text:string}[]=data.notebook?.found===true&&Array.isArray(data.notebook.lines)
        ? data.notebook.lines.filter((v:any)=>typeof v?.ref==='string'&&v.ref&&typeof v.text==='string'&&v.text.trim()) : []
      const selected=lines.find(item=>item.ref===line)
      if(line&&(!selected||read.rows.some(row=>row.causedBy!==line)))return refusal()
      if(read.next&&read.next!==after)result.more=pageKey(line,read.next)
      result.title=selected?'Behind this line':'Listening scorecard'
      result.body=selected?selected.text+(read.rows.length?'':'\nNo forecasts for this line yet.'):[card.settled?card.heardThrough+' of '+card.settled+' heard through':'No settled forecasts yet',
        [card.open+' open',card.overdue?card.overdue+' overdue':'',card.noVerdict?card.noVerdict+' without a verdict':''].filter(Boolean).join(' · '),
        ...card.byKind.filter(g=>g.resolved>0&&g.rate!==null).map(g=>g.label.replace(/_/g,' ')+' · '+heardOf(g)+' of '+g.resolved+' heard through')
      ].join('\n')
      if(read.truncated)result.body+='\nThe listening record is incomplete.'
      if(!line&&!after){
        const seen=new Set<string>()
        for(const item of lines){
          if(seen.has(item.ref))continue
          seen.add(item.ref)
          result.rows.push({key:pageKey(item.ref,''),title:item.text,detail:'Behind this line'})
        }
      }
      result.rows.push(...read.rows.map((r,i)=>({key:'forecast:'+i,title:r.title||r.kind.replace(/_/g,' ')||'Forecast',
        detail:[outcomeWords(r),r.pHeard===null?'':Math.round(r.pHeard*100)+'% predicted',longDate(r.forecastAt)].filter(Boolean).join(' · ')})))
    }else if(area==='My notebook'){
      const edition=await json('/api/texture/edition')
      if(edition?.found===true)await texture(edition.doc_id)
      else if(edition?.found===false)result.body='No notebook yet.'
      else refusal()
    }else if(area==='Textures'){
      if(key.startsWith('doc:'))await texture(key.slice(4))
      else{
        const data=await json('/api/texture/documents?limit=500'+cursor)
        if(!Array.isArray(data?.documents))return refusal()
        for(const d of data.documents)if(d?.doc_id&&!d.archived_at)result.rows.push({key:'doc:'+d.doc_id,title:d.title||'Untitled',detail:longDate(d.updated_at||'')})
        if(data.next_cursor)result.more='cursor:'+data.next_cursor
      }
    }else if(area==='Library'){
      Object.assign(result,await shelf(json,owner,computer,key))
    }else if(area==='Takes'){
      const base='/api/platform/takes'
      if(key==='blocks'||key.startsWith('blocked:')){
        const data=await json(base+'/blocks')
        if(!Array.isArray(data?.blocks))return refusal()
        const list=blocksOf(data)
        if(key==='blocks')result.rows=list.map(b=>({key:'blocked:'+b.blockID,title:b.handle,detail:'Blocked'}))
        else{
          const row=list.find(b=>'blocked:'+b.blockID===key)
          if(!row)return refusal()
          result.body=row.handle
        }
      }else if(key==='mine'||key.startsWith('own:')){
        const data=await json(base+'?mine=1')
        if(!Array.isArray(data?.takes))return refusal()
        const list=mineOf(data)
        if(key==='mine')result.rows=list.map(t=>({key:'own:'+t.takeID,title:t.transcript||'My take',detail:t.outcomes?t.outcomes.heard+' heard · '+t.outcomes.skipped+' skipped':''}))
        else{
          const row=list.find(t=>'own:'+t.takeID===key)
          if(!row)return refusal()
          result.body=row.transcript||'My take'
        }
      }else{
        const data=await json(base+'?limit=50')
        if(!Array.isArray(data?.takes))return refusal()
        const list=takesOf(data)
        if(!key)result.rows=[{key:'mine',title:'My takes',detail:''},{key:'blocks',title:'Blocked publishers',detail:''},...list.map(t=>({key:'listen:'+t.takeID,title:t.transcript||'Listen',detail:t.publisher}))]
        else{
          const row=list.find(t=>'listen:'+t.takeID===key)
          if(!row)return refusal()
          result.title=row.publisher
          result.body=row.transcript||'Listen'
        }
      }
    }else if(area==='Activity'){
      if(key.startsWith('event:')){
        await texture(key.slice(key.indexOf(':',6)+1))
      }else{
        if(key&&!/^before:[1-9][0-9]*$/.test(key))return refusal()
        const before=key?Number(key.slice(7)):0
        if(!Number.isSafeInteger(before))return refusal()
        const reply=await get('/api/changelog?minor=1&limit=50'+(before?'&before='+before:''))
        const now=Date.parse(reply.headers.get('date')||'')
        const feed=await reply.json()
        if(!Array.isArray(feed?.events))return refusal()
        const events=activityItems(feed)
        if(events.length!==feed.events.length)return refusal()
        result.unreadCount=events.filter(item=>item.unseen).length
        const groups=['computer','desk','paper']
        const labels=['Your computer','The desk','The paper and you']
        result.rows=groups.flatMap(group=>events.filter(item=>item.group===group)).map((item,n)=>{
          let key='note:'+n
          if(item.target.startsWith('texture:')){
            const id=item.target.slice(8)
            if(id!=='.'&&id!=='..'&&!/[\\/\0]/.test(id))key='event:'+n+':'+id
          }else if(item.target.startsWith('pub:')&&(publicationRoute.test('/'+item.target.slice(4))||publicationRoute.test('/'+item.target.slice(4).replace(/\/v[1-9]\d*$/,'')))){
            key='story:'+n+':/'+item.target.slice(4)
          }
          const mins=Math.floor((now-item.at)/60000)
          const age=item.at>0&&mins>=0&&mins<60?(mins===0?'Just now':mins+' min ago'):item.stamp&&item.stamp+' UTC'
          return {key,title:item.detail||item.label,snippet:labels[+groups.indexOf(item.group)],unread:item.unseen,
            detail:[item.detail?item.label:'',item.title,age].filter(Boolean).join(' · ')}
        })
        const next=feed.next_before
        if(Number.isSafeInteger(next)&&next>0&&(!before||next<before))result.more='before:'+next
      }
    }else if(area==='Chat'){
      const scoped=/^before:([a-z][a-z0-9_.-]*):([a-zA-Z0-9_.-]+):(.+)$/.exec(key)
      const prior=scoped?.slice(1)??/^prior:([a-zA-Z0-9_.-]+):(.+)$/.exec(key)
      if(key.startsWith('skills:')){
        const desk=key.slice(7)
        if(!validDesk(desk))return refusal()
        const data=await json('/api/skills')
        if(!Array.isArray(data?.skills))return refusal()
        for(const skill of groupSkills(data.skills,'')){
          const command=parseMacro('/'+skill.slug)
          if(!SLUG_RE.test(skill.slug)||!command||command.local||command.picker||skill.source==='builtin'||skill.target&&skill.target!=='desk:'+desk)continue
          result.rows.push({key:skill.slug,title:skill.name||skill.slug,detail:skill.description,stamp:skill.group})
        }
      }else if(key==='targets'){
        const data=await json('/api/chat/targets')
        if(!Array.isArray(data?.desks))return refusal()
        for(const entry of data.desks){
          if(!validDesk(entry?.slug)||typeof entry.label!=='string'||!Array.isArray(entry.accepts))return refusal()
          if(entry.accepts.includes('manual'))result.rows.push({key:'desk:'+entry.slug,title:entry.label.trim()||entry.slug,detail:''})
        }
      }else if(key.startsWith('thread:')||prior){
        const id=prior?prior[2]:key.slice(7)
        const thread=await json('/api/chat/threads/'+segment(id))
        if(thread?.thread_id!==id||thread.target?.kind!=='desk'||!thread.target.slug||!Array.isArray(thread.rows)||!thread.rows.length)return refusal()
        const desk=thread.target.slug
        const boundary=prior?thread.rows.findIndex((row:any)=>row?.turn_id===prior[1]&&row.role==='user'):thread.rows.length
        if(!validDesk(desk)||prior&&(desk!==(scoped?.[1]??'autoradio')||boundary<0))return refusal()
        const lines:string[]=thread.truncated?['Some older turns are unavailable.']:[]
        const part=(kind:string,text:string)=>result.preview.push({kind,text,level:0,href:''})
        if(thread.truncated)part('note',lines[0])
        for(const [index,row] of thread.rows.entries()){
          if(row?.thread_id!==id||row.target?.kind!=='desk'||row.target.slug!==desk||!['user','desk'].includes(row.role)||typeof row.text!=='string')return refusal()
          if(index>=boundary)continue
          const label=row.role==='user'?'You':desk
          const state=['failed','interrupted'].includes(row.status)?(' · '+row.status):''
          lines.push(label+state+'\n'+row.text)
          part(row.role,row.text)
          if(state)part('note',label+state)
          if(Array.isArray(row.attachments))for(const att of row.attachments)if(typeof att?.title==='string'){
            lines.push('Attachment · '+att.title)
            part('note','Attachment · '+att.title)
          }
        }
        result.title=desk
        result.body=lines.join('\n\n')
        result.thread=id
      }else{
        const data=await json('/api/chat/threads?limit=20'+(key.startsWith('cursor:')?'&after='+encodeURIComponent(key.slice(7)):''))
        if(!Array.isArray(data?.threads))return refusal()
        for(const t of data.threads){
          if(typeof t?.thread_id!=='string'||!t.thread_id||t.target?.kind!=='desk'||!t.target.slug)return refusal()
          result.rows.push({key:'thread:'+t.thread_id,title:t.title||'Untitled conversation',detail:t.target.slug+' · '+(t.updated_at||'')})
        }
        if(data.next)result.more='cursor:'+data.next
      }
    }else if(area==='Mail'){
      if(key==='drafts'){
        const list=await json('/api/email/drafts')
        if(!Array.isArray(list?.drafts))return refusal()
        result.title='Pending drafts'
        for(const item of list.drafts){
          const draft=parseDraft(item)
          if(!draft.id||draft.status!=='draft_pending_owner_approval')return refusal()
          result.rows.push({key:'draft:'+draft.id,title:draft.subject||'No subject',stamp:'Draft',detail:'To '+draft.to.join(', ')})
        }
      }else if(key.startsWith('draft:')){
        const id=key.slice(6)
        const data=await json('/api/email/drafts/'+segment(id))
        const draft=parseDraft(data)
        if(draft.id!==id||!draft.from||!draft.to.length)return refusal()
        result.title=draft.subject
        const pending=draft.status==='draft_pending_owner_approval'
        const status=pending?'Saved · not sent':draft.status==='sent'?'Sent · delivery not confirmed':'Status · '+draft.status
        const lines=[status,'From '+draft.from,'To '+draft.to.join(', ')]
        if(data.cc_addresses?.length)lines.push('Cc '+data.cc_addresses.join(', '))
        if(data.bcc_addresses?.length)lines.push('Bcc '+data.bcc_addresses.join(', '))
        if(data.attachments?.length)lines.push('Attachments · '+data.attachments.map((a:any)=>a.filename).join(', '))
        if(data.html_body)lines.push('Includes HTML. Review the complete message before approval.')
        result.body=lines.join('\n')+'\n\n'+draft.text
        if(pending&&typeof data.version_hash==='string')result.approval=data.version_hash
      }else if(key.startsWith('message:')){
        const id=key.slice(8)
        const detail=parseDetail(await json('/api/email/messages/'+segment(id)))
        if(detail.summary.id!==id)return refusal()
        result.title=detail.summary.subject||'No subject'
        result.reply=detail.summary.trust==='quarantined'?'':detail.summary.direction==='outbound'?addressOnly(detail.to[0]??''):detail.replyTo||detail.summary.fromAddress
        result.subject=replySubject(detail.summary.subject)
        const sender=detail.summary.fromAddress
        const display=detail.summary.fromDisplay
        const fromLine=display&&display!==sender?display+' <'+sender+'>':sender
        result.envelope=[fromLine,detail.to.length?'To '+detail.to.join(', '):'',detail.cc.length?'Cc '+detail.cc.join(', '):'',longDate(detail.summary.at),
          detail.summary.trust==='quarantined'?'Quarantined · This sender could not be trusted.':detail.summary.trust==='unverified'?'Unverified sender':''].filter(Boolean).join('\n')
        result.hasOriginal=detail.html.trim()!==''
        if(original&&result.hasOriginal)formatted=detail.html
        const readable=blocks(detail.text,detail.html)
        const note=detail.attachments.length?'Attachments · '+detail.attachments.map(a=>safeFilename(a.filename)).join(', ')+'\nInbound download unavailable.':''
        const footer=[readable.cut?'Message shortened.':'',note].filter(Boolean).join('\n\n')
        result.body=[...readable.blocks.map(block=>block.text),footer].filter(Boolean).join('\n\n')
        if(readable.blocks.some(b=>b.kind==='quote'||b.kind==='sig')){
          for(const block of readable.blocks){
            const kind=block.kind==='quote'?'mail-quote':block.kind
            const previous=result.preview.at(-1)
            if(kind==='mail-quote'&&previous?.kind===kind)previous.text+='\n\n'+block.text
            else result.preview.push({kind,text:block.text,level:0,href:''})
          }
          if(footer)result.preview.push({kind:'mail-note',text:footer,level:0,href:''})
        }
      }else{
        const thread=key.startsWith('thread:')?JSON.parse(key.slice(7)):null
        const location=thread?thread.folder||'inbox':key.split(':')[0]
        const folder=location==='sent'||location==='quarantine'?location:'inbox'
        const page=thread?thread.cursor:key.includes(':')?key.slice(key.indexOf(':')+1):''
        const messages=await get('/api/email/messages?folder='+folder+'&limit=100'+(page?'&cursor='+encodeURIComponent(page):''))
        const data=await messages.json()
        if(!Array.isArray(data?.messages))return refusal()
        const inbox=parseList(data)
        const rows=inbox.rows.filter(r=>r.id)
        if(thread){
          const selected=rows.find(r=>r.id===thread.id)
          if(!selected)return refusal()
          result.title=selected.subject
          result.rows=threadOf(selected,rows).map(m=>({key:'message:'+m.id,title:m.snippet||m.subject,detail:from(m),stamp:shortDate(m.at,Date.parse(messages.headers.get('date')||'')||0),unread:isUnread(m),snippet:''}))
        }else{
          if(folder==='inbox' && inbox.unread>0)result.unreadCount=inbox.unread
          const byID=new Map(rows.map(m=>[m.id,m]))
          result.rows=threadRows(rows,Date.parse(messages.headers.get("date")||"")||0).map(r=>{
            const top=byID.get(r.id)!
            const members=r.count>1?threadOf(top,rows):[top]
            return {
            terms:members.map(m=>[m.subject,m.snippet,m.fromAddress,m.fromDisplay].join(' ')).join(' '),
            attached:members.some(m=>m.hasAttachments),
            key:r.count>1?'thread:'+JSON.stringify({id:r.id,cursor:page,folder}):'message:'+r.id,
            title:r.subject,snippet:r.snippet,stamp:r.stamp,unread:r.unread,detail:r.sender+(r.count>1?' · '+r.count+' messages':'')
            }
          })
          if(inbox.next)result.more=folder+':'+inbox.next
        }
      }
    }else if(area==='Files'||area==='Imported documents'){
      const root=area==='Files'?'/':'/Imported documents'
      const selection=key.startsWith('chapter:')?JSON.parse(key.slice(8)):null
      if(selection!==null&&(!Array.isArray(selection)||selection.length!==2||selection.some(v=>typeof v!=='string'||!v)))return refusal()
      const file=key.startsWith('file:')||!!selection
      if(key&&!file&&!key.startsWith('folder:'))return refusal()
      const path=selection?selection[0]:key?key.slice(file?5:7):root
      if(normalize(path)!==path||path.includes('\\')||root!=='/'&&path!==root&&!path.startsWith(root+'/'))return refusal()
      const endpoint='/api/files'+encodePath(path)
      if(file){
        result.title=nameOf(path)
        const kind=kindOf(result.title,false)
        if(selection&&kind!=='epub')return refusal()
        if(kind==='epub'){
          try{
            const bytes=await originalBytes(await get(endpoint+'?disposition=inline'),maxBytes(kind))
            const book=await parseEpub(bytes)
            if(selection){
              const chapter=book.chapters.find(c=>c.href===selection[1])
              if(!chapter)return refusal()
              result.title=chapter.title||result.title
              const index=book.chapters.indexOf(chapter)
              for(const i of [index-1,index+1]){
                const other=book.chapters[+i]
                if(other)result.rows.push({key:'chapter:'+JSON.stringify([path,other.href]),title:other.title||'Chapter '+(i+1),detail:i<index?'previous':'next'})
              }
              const images=new Map(Object.entries(book.images))
              for(const block of chapter.blocks){
                if(block.kind==='image')illustrations.push({alt:block.text,image:images.get(block.image)!})
              }
              result.preview=chapter.blocks.map(b=>({kind:b.kind==='heading'?'h':b.kind,level:b.level,
                text:(b.marker?b.marker.trimEnd()+' ':'')+b.text,href:''}))
            }else{
              for(const [index,c] of book.chapters.entries())result.rows.push({key:'chapter:'+JSON.stringify([path,c.href]),title:c.title||'Chapter '+(index+1),detail:''})
              if(!book.chapters.length)result.body='This book has no readable chapters.'
            }
          }catch(error){
            if(selection)throw error
            result.body=error instanceof EpubError?error.message:'Could not open this book. Check the file and connection.'
          }
          if(!selection)result.rows.push({key:'extract',title:'Open as Texture',detail:'Creates a copy if needed'})
        }else if(readableDocument(path)){
          try{
            const bytes=await originalBytes(await get(endpoint+'?disposition=inline'),Math.min(MEMORY_MAX,maxBytes(kind)))
            result.preview=await readDocument(path,bytes)
          }catch(error){
            result.body=error instanceof RangeError?'This file is too large to preview.':'Could not read the original text. Try downloading the file.'
          }
          if(extractable(path))result.rows.push({key:'extract',title:'Open as Texture',detail:'Creates a copy if needed'})
        }else if(extractable(path)){
          result.body='Open a Texture copy to read extracted text. An existing copy can differ from the file.'
          result.rows.push({key:'extract',title:'Open as Texture',detail:'Creates a copy if needed'})
        }else if(kind==="csv"){
          const bytes=await originalBytes(await get(endpoint+"?disposition=inline"),maxBytes(kind))
          const cut=bytes.length>256000
          const rows=parseCsv(new TextDecoder().decode(cut?withoutPartialUTF8(bytes.subarray(0,256000)):bytes),path.toLowerCase().endsWith(".tsv")?"\t":",",301)
          if(cut)rows.pop() // never present a partial record as complete
          if(rows.length)result.panels=[tablePanel(rows,cut)]
          else result.body=cut?"First row too large to preview. Download the original.":"Empty file"
        }else if(!["text","code","markdown"].includes(kind))result.body='This file needs a document or media viewer.'
        else result.body=await readText(await get(endpoint+'?disposition=inline'),maxBytes(kind))||'Empty file'
        if(kind==='markdown')result.preview=markdown(result.body)
      }else{
        const directoryResponse=await get(endpoint)
        const now=Date.parse(directoryResponse.headers.get('date')||'')||0
        const entries=await directoryResponse.json()
        if(!Array.isArray(entries))return refusal()
        result.title=path===root?area:nameOf(path)
        for(const entry of entries){
          const name=entry?.name,folder=entry?.type==='directory'
          if(typeof name!=='string'||!validName(name)||name.includes('\\')||!folder&&entry.type!=='file')continue
          result.rows.push({key:(folder?'folder:':'file:')+join(path,name),title:name,detail:folder?'Folder':Number.isSafeInteger(entry.size)&&entry.size>=0?sizeLabel(entry.size):'',
            canCopy:!folder&&extractable(name),bytes:Number.isSafeInteger(entry.size)&&entry.size>0?entry.size:0,
            stamp:dateLabel(parseDate(entry.modified),now),modified:parseDate(entry.modified)??0,format:kindLabel(kindOf(name,folder))})
        }
        result.rows.sort((a,b)=>Number(b.key.startsWith('folder:'))-Number(a.key.startsWith('folder:'))||standardCompare(a.title,b.title))
      }
    }else return refusal()
    await verify()
    if(formatted)original?.(formatted)
    if(illustrations.length){
      const slots=illustrate?.(illustrations)??[]
      let i=0
      for(const part of result.preview)if(part.kind==='image'){
        const slot=slots[i++]
        if(slot)part.slot=slot
        else{
          part.kind='paragraph'
          part.text=part.text||'[image]'
        }
      }
    }
    return result
  }
}

// Reading an existing copy is GET-only. Resolving a file can create a
// document, so only an explicit action may enter this path.
function extractable(path:string){
  return /\.(pdf|epub|docx|pptx|html?|xhtml|rtf|odt)$/i.test(path)
}
export function openCopy(request:typeof fetch,browserOrigin:string){
  return async(owner:string,computer:string,area:string,key:string)=>{
    const error={id:''}
    const path=key.slice(5)
    if(!computer||!key.startsWith('file:')||!extractable(path)||normalize(path)!==path||!path.startsWith('/')||path.includes('\\')||
       !path.slice(1).split('/').every(validName)||area!=='Files'&&(area!=='Imported documents'||!path.startsWith('/Imported documents/')))return error
    const check=()=>workspace(request,browserOrigin)(owner,computer,'scope','')
    try{
      await check()
      const reply=await request(origin+'/api/texture/files/open-scoped',{method:'POST',credentials:'include',redirect:'error',cache:'no-store',
        headers:{'Content-Type':'application/json','X-Choir-Computer':computer},...withDeadline(60000),
        body:JSON.stringify({expected_owner:owner,expected_computer:computer,source_path:path.slice(1),title:nameOf(path),initial_content:''})})
      if(reply.status!==200&&reply.status!==201)return error
      const data=await reply.json()
      const pair=[data.doc_id,data.current_revision_id]
      if(pair.some(id=>typeof id!=='string'||!id))return error
      pair.forEach(segment)
      const id='copy:'+JSON.stringify(pair)
      await workspace(request,browserOrigin)(owner,computer,area,id)
      return {id}
    }catch{return error}
  }
}
