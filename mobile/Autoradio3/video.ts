import {authorizeOk,readHandle,YT_BASE,parseYouTubeUrl,decodeStatus,decodeSubscriptions,decodePlaylists,decodePlaylistItems,decodeSearch,decodeLatest,failureOf} from '../AutoradioLab/shows-youtube-model.ts'
import {withDeadline} from './timeout-host.ts'
const site='https://choir.news'
export function videoInput(text:string){
 const clean=text.trim(),link=parseYouTubeUrl(clean)
 const query=link||/^(?:[a-z][a-z0-9+.-]*:|www\.|\/\/)/i.test(clean)?'':clean.slice(0,200)
 return {id:link?.videoId??'',start:link?.startSec??0,query}
}
type Row={key:string,id:string,title:string,detail:string,video:string}
export async function videoShelf(origin:string,owner:string,tab:string,query:string,list:string,cursor:string,get:typeof fetch=fetch){
 const blank={owner,configured:false,rows:[] as Row[],note:'',next:'',channel:'',stale:false,connected:false}
 if(origin!==site||!owner)return {...blank,note:'Sign in to see your YouTube library.'}
 const opts={credentials:'include',redirect:'error',cache:'no-store',referrerPolicy:'no-referrer',...withDeadline(15000)} as const
 async function check(){
   const res=await get(site+'/auth/session',opts)
   const body=res.ok&&await res.json()
   if(!body?.authenticated||body.user?.id!==owner)throw Error('Account changed')
 }
 await check()
 const status=await get(site+YT_BASE+'status',opts)
 if(!status.ok)throw Error('Connection unavailable')
 const info=decodeStatus(await status.json())
 if(!info)throw Error('Missing connection')
 if(!info.configured||!info.connected)return {...blank,configured:info.configured,note:info.configured?'YouTube is not connected.':'YouTube libraries are unavailable here.'}
 const params=new URLSearchParams()
 let route='latest',decode=decodeLatest
 if(list){
   if(!/^[A-Za-z0-9_-]{2,64}$/.test(list))throw Error('Invalid list')
   route='playlist-items';decode=decodePlaylistItems;params.set('playlist_id',list)
 }else if(tab==='Playlists'){route='playlists';decode=decodePlaylists}
 else if(tab==='Subscriptions'){route='subscriptions';decode=decodeSubscriptions}
 else if(tab==='YouTube'&&query){route='search';decode=decodeSearch;params.set('q',query)}
 if(cursor)params.set('page_token',cursor)
 const response=await get(site+YT_BASE+route+(params.size?'?'+params:''),opts)
 if(!response.ok)return {...blank,note:failureOf(response.status,await response.text()).message}
 const page=decode(await response.json())
 if(!page)throw Error('Invalid page')
 await check()
 return {...blank,configured:true,connected:true,channel:info.channelTitle,next:page.next,stale:page.stale,
   rows:page.rows.map(r=>({key:r.key,id:r.id,title:r.title,detail:r.detail,video:r.playable?r.videoId:''}))}
}

// Only this tab holds the binding and the inspected completion. Consume
// before awaiting the next step, including on ambiguous delivery.
export function channelSession(get?:typeof fetch){
 let held:{owner:string,tick:number,binding:string,handle:string,id:string}|undefined
 return async(origin:string,owner:string,op:string,text:string,tick:number)=>{
  const result=(step:string,url='',title='')=>({step,url,title,owner,tick})
  const prior=held
  held=undefined
  if(origin!==site||!owner||!['start','inspect','redeem','disconnect'].includes(op))return result('error')
  const body:Record<string,string>={}
  if(op==='start')body.return_target='web'
  if(op==='inspect'||op==='redeem'){
   if(!prior||prior.owner!==owner||prior.tick!==tick)return result('error')
   body.session_binding=prior.binding
   if(op==='inspect'){
    body.handle=readHandle(text).handle
    if(!body.handle||prior.id)return result('error')
   }else{
    if(!prior.id)return result('error')
    body.handle=prior.handle
    body.confirm_channel_id=prior.id
   }
  }
  try{
   const response=await (get??fetch)(site+YT_BASE+'scoped/'+(op==='disconnect'?op:'connect/'+op),{
    method:'POST',credentials:'include',redirect:'error',cache:'no-store',referrerPolicy:'no-referrer',
    headers:{'Content-Type':'application/json','X-Choir-Expected-Owner':owner},
    body:JSON.stringify(body),...withDeadline(20000)})
   if(response.status>=400&&response.status<500)return result('error')
   if(response.status!==200)throw Error()
   const data=await response.json()
   if(op==='start'){
    if(!authorizeOk(data.authorize_url)||typeof data.session_binding!=='string'||!/^[A-Za-z0-9._~/-]{1,128}$/.test(data.session_binding))return result('error')
    held={owner,tick,binding:data.session_binding,handle:'',id:''}
    return result('opened',data.authorize_url)
   }
   if(op==='inspect'){
    if(typeof data.channel_id!=='string'||!data.channel_id.trim()||data.channel_id.length>128||typeof data.channel_title!=='string')return result('error')
    held={owner,tick,binding:body.session_binding,handle:body.handle,id:data.channel_id}
    return result('confirm','',data.channel_title.trim().slice(0,200)||data.channel_id)
   }
   return result((op==='disconnect'?data.disconnected===true:data.connected===true&&data.channel_id===body.confirm_channel_id)?'done':'unknown')
  }catch{return result(op==='disconnect'||op==='redeem'?'unknown':'error')}
 }
}
