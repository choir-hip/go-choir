// Owner controls use the existing compute monitor and planned-update routes.
// Only the button action can issue a POST. An ambiguous reply requires a read.
import {withDeadline} from './timeout-host.ts'
const refuse=():never=>{throw Error('Cannot verify the selected computer')}
function client(request:typeof fetch,origin:string,owner:string,id:string){
  if(origin!=='https://choir.news'||!owner||!id||id==='.'||id==='..'||/[\\/\0]/.test(id))return refuse()
  const path='/api/computers/'+encodeURIComponent(id)
  const send=(route:string,body?:object)=>{
    const headers:Record<string,string>={accept:'application/json'}
    if(route!=='/auth/session'&&route!=='/api/compute/status')headers['X-Choir-Computer']=id
    if(body)headers['Content-Type']='application/json'
    return request(origin+route,{method:body?'POST':'GET',headers,body:body?JSON.stringify(body):undefined,
      credentials:'include',cache:'no-store',redirect:'error',...withDeadline(15000)})
  }
  async function get(route:string){
    const r=await send(route)
    if(!r.ok)return refuse()
    return r.json()
  }
  async function verify(){
    const session=await get('/auth/session')
    if(session?.authenticated!==true||session.user?.id!==owner)return refuse()
    const data=await get('/api/compute/status')
    const list=data.computers.filter((c:any)=>(c?.kind??'interactive')==='interactive'&&c.computer_id)
    const selected=list.find((c:any)=>c.current===true)??list[0]
    if(selected?.computer_id!==id||!selected.desktop_id||typeof selected.desktop_id!=='string')return refuse()
    return {desktop:selected.desktop_id,allowed:data.capabilities?.wake_current_computer===true}
  }
  return {path,send,get,verify}
}

export async function computerPage(request:typeof fetch,origin:string,owner:string,id:string){
  const {get,path,verify}=client(request,origin,owner,id)
  const before=await verify()
  const status=await get(path+'/lifecycle/status')
  if(status?.computer_id!==id||!status.state||typeof status.state!=='string'||status.desktop_id&&status.desktop_id!==before.desktop)return refuse()
  const update=await get(path+'/update').catch(()=>null)
  const after=await verify()
  if(after.desktop!==before.desktop)return refuse()
  const known=update?.computer_id===id&&(update.update_available===null||typeof update.update_available?.target==='string'&&update.update_available.target!=='')
  const held=status.held===true
  const wake=!held&&['stopped','hibernated','degraded','failed'].includes(status.state)&&after.allowed
  const available=!held&&status.state==='active'&&known&&!!update.update_available
  const detail=held?'On hold. '+(status.hold_reason||''):wake?'Ready to wake.':!known?'Could not check for updates.':update.update_available?'Update available.':'Up to date.'
  return {desktop:after.desktop,state:status.state,detail,wake,available}
}

export async function computerAction(request:typeof fetch,origin:string,owner:string,id:string,op:string){
  let attempted=false
  try{
    const {path,send}=client(request,origin,owner,id)
    const view=await computerPage(request,origin,owner,id)
    if(op==='wake'?!view.wake:op!=='update'||!view.available)return {state:'refused'}
    const body=op==='wake'?{action:'wake_verified_computer',expected_owner:owner,expected_computer:id,desktop_id:view.desktop}:{idempotency_key:crypto.randomUUID()}
    attempted=true
    const r=await send(op==='wake'?'/api/compute/recovery':path+'/lifecycle/update',body)
    if(r.status===409)return {state:op==='update'&&(await r.json()).outcome==='deferred'?'busy':'refused'}
    if(r.status>=400&&r.status<500&&r.status!==408)return {state:'refused'}
    if(op==='update'&&r.status===201)return {state:'requested'}
    if(op==='update'&&r.status===200&&(await r.json()).outcome==='current')return {state:'current'}
    if(op==='wake'&&(r.status===200||r.status===202)&&(await r.json()).ok===true)return {state:'requested'}
  }catch{}
  return {state:attempted?'unknown':'refused'}
}
