import {parseMacro,activeMacro} from '../AutoradioLab/skill-model.ts'
type Turn={chosen?:string,slug?:string,text?:string,continuing?:boolean,owner:string,computer:string,thread:string,id:string,words:string,address:string,title:string}
type Outcome={state:string,answer:string,computer:string,thread:string,id:string,owner:string}
const origin='https://choir.news'
export const validDesk=(s:unknown):s is string=>typeof s==='string'&&/^[a-z][a-z0-9_.-]{0,63}$/.test(s)
const desk=(value:unknown,slug:string)=>typeof value==='object'&&value!==null&&'kind' in value&&value.kind==='desk'&&'slug' in value&&value.slug===slug
const validID=(s:string)=>/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/.test(s)
const bytes=(s:string)=>new TextEncoder().encode(s).length
function readSettlement(data:unknown,t:Turn){
  if(!data||typeof data!=='object'||!('thread_id' in data)||data.thread_id!==t.thread||!('target' in data)||!desk(data.target,t.slug??'autoradio')||!('rows' in data)||!Array.isArray(data.rows))return null
  const rows=data.rows.filter(row=>row?.thread_id===t.thread&&desk(row.target,t.slug??'autoradio'))
  if(rows.length!==data.rows.length)return null
  const prompt=rows.find(row=>row.role==='user'&&row.turn_id===t.id&&row.text===t.words)
  if(!prompt)return null
  const reply=rows.find(row=>row.role==='desk'&&row.turn_id===t.id+'.r'&&row.parent_turn_id===t.id)
  if(reply?.status==='failed'||reply?.status==='interrupted')return {state:'failed',answer:''}
  if(t.slug&&t.slug!=='autoradio'){
    if(reply?.status==='accepted'&&prompt.status==='submitted')return {state:'accepted',answer:''}
    if(!reply&&prompt.status==='queued')return {state:'queued',answer:''}
  }
  if(reply?.status==='completed'&&typeof reply.text==='string'&&reply.text.trim())return {state:'answered',answer:String(reply.text)}
  return null
}
export function readAnswer(data:unknown,t:Turn){
  return readSettlement(data,t)?.answer??''
}
function historyFor(data:any,id:string,slug:string){
  if(data?.thread_id!==id||!desk(data.target,slug)||!Array.isArray(data.rows)||!data.rows.length)throw Error('Thread changed')
  const lines:{role:string,text:string}[]=[]
  for(const row of data.rows){
    if(row?.thread_id!==id||!desk(row.target,slug)||!['user','desk'].includes(row.role)||typeof row.text!=='string')throw Error('Turn changed')
    if(!row.text.trim()||row.role==='desk'&&row.status!=='completed')continue
    let text='',size=0
    for(const c of row.text.trim()){
      size+=bytes(c)
      if(size>1000)break
      text+=c
    }
    lines.push({role:row.role==='user'?'listener':'radio',text})
  }
  return lines.slice(-8)
}
export function askClient(request:typeof fetch){
  return async (t:Turn,send:boolean):Promise<Outcome>=>{
    t={...t,words:t.words.trim()}
    const target={kind:'desk',slug:t.slug??'autoradio'}
    let computer=t.computer
    const result=(state:string,answer='')=>({state,answer,computer,thread:t.thread,id:t.id,owner:t.owner})
    if(!validDesk(target.slug)||!t.owner||!t.words.trim()||bytes(t.words)>2000||bytes(t.title)>300||bytes(t.address)>512||!validID(t.thread)||!validID(t.id))return result('invalid')
    async function read(path:string,workspace=false){
      const headers:Record<string,string>={accept:'application/json'}
      if(workspace)headers['X-Choir-Computer']=computer
      const r=await request(origin+path,{headers,credentials:'include',redirect:'error',cache:'no-store',signal:AbortSignal.timeout(15000)})
      if(!r.ok)throw Error('Unavailable')
      return r.json()
    }
    async function sameOwner(){
      const body=await read('/auth/session')
      return body?.authenticated===true&&body.user?.id===t.owner
    }
    let attempted=!send
    try{
      if(!await sameOwner())return result(attempted?'uncertain-owner':'changed')
      const status=await read('/api/compute/status')
      const list=Array.isArray(status?.computers)?status.computers.filter((c:{kind?:string,computer_id?:string})=>(c?.kind??'interactive')==='interactive'&&typeof c?.computer_id==='string'&&c.computer_id):[]
      const selected=(list.find((c:{current?:boolean})=>c.current===true)??list[0])?.computer_id
      if(!selected||(!computer&&!send)||computer&&selected!==computer)return result(attempted?'uncertain-owner':'changed')
      computer=selected
      let macro
      const command=send?parseMacro(t.words):null
      if(command){
        if(command.local||command.picker)return result('local')
        const roster=await read('/api/skills',true)
        if(!Array.isArray(roster?.skills))return result('unsent')
        const skill=activeMacro(t.words,roster.skills)
        if(skill){
          if(skill.target && skill.target!=='desk:'+target.slug)return result('wrongdesk')
          if(skill.args==='required'&&!command.args.trim())return result('arguments')
          macro={slug:skill.slug,args:command.args}
        }else if(t.chosen===command.slug)return result('unsent')
      }
      const history=send&&t.continuing?historyFor(await read('/api/chat/threads/'+t.thread,true),t.thread,target.slug):undefined
      if(!await sameOwner())return result(attempted?'uncertain-owner':'changed')
      if(send){
        attempted=true
        try{
          const response=await request(origin+'/api/chat/turns',{method:'POST',headers:{'content-type':'application/json',accept:'text/event-stream','X-Choir-Computer':computer},credentials:'include',redirect:'error',signal:AbortSignal.timeout(120000),body:JSON.stringify({turn_id:t.id,thread_id:t.thread,words:t.words,target,macro,history,page:{address:t.address,title:t.title,text:t.text||undefined}})})
          if([400,401,403,404,409,413,422,429].includes(response.status)){
            await response.body?.cancel().catch(()=>{})
            return result('refused')
          }
          // Drain the stream. A stream end alone is not proof of delivery.
          const reader=response.body?.getReader()
          if(reader)while(!(await reader.read()).done){}
        }catch{/* Reconcile by identity, never repeat the POST. */}
      }
      if(!await sameOwner())return result(attempted?'uncertain-owner':'changed')
      const settlement=readSettlement(await read('/api/chat/threads/'+t.thread,true),t)
      if(!await sameOwner())return result(attempted?'uncertain-owner':'changed')
      return settlement?result(settlement.state,settlement.answer):result('unknown')
    }catch{return result(attempted?'unknown':'unsent')}
  }
}
export async function ask(t:Turn,send:boolean):Promise<Outcome>{
  if(typeof window==='undefined'||window.location.origin!==origin)throw Error('Browser session required')
  return askClient(fetch)(send?{...t,continuing:!!t.thread,thread:t.thread||crypto.randomUUID(),id:crypto.randomUUID()}:t,send)
}

export function articleContext(address:string,content:string,selection:string){
  if(!/^https:\/\/choir\.news\/pub\/texture\/[\p{L}\p{N}_-]+\/v[1-9]\d*$/u.test(address))return {text:'',selected:false,shortened:false}
  const quote=selection.trim()
  const selected=!!quote&&content.includes(quote)
  const source=selected?quote:content
  let text='',length=0
  for(const rune of source){
    const cp=rune.codePointAt(0)!
    length+=cp<128?1:cp<2048?2:cp<65536?3:4
    if(length>48*1024)break
    text+=rune
  }
  return {text,selected,shortened:text.length<source.length}
}
