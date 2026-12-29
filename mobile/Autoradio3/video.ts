import {YT_BASE,parseYouTubeUrl,decodeStatus,decodeSubscriptions,decodePlaylists,decodePlaylistItems,decodeSearch,decodeLatest,failureOf} from '../AutoradioLab/shows-youtube-model.ts'
const site='https://choir.news'
export function videoInput(text:string){
 const clean=text.trim(),link=parseYouTubeUrl(clean)
 const query=link||/^(?:[a-z][a-z0-9+.-]*:|www\.|\/\/)/i.test(clean)?'':clean.slice(0,200)
 return {id:link?.videoId??'',start:link?.startSec??0,query}
}
type Row={key:string,id:string,title:string,detail:string,video:string}
export async function videoShelf(origin:string,owner:string,tab:string,query:string,list:string,cursor:string,get:typeof fetch=fetch){
 const blank={owner,rows:[] as Row[],note:'',next:'',channel:'',stale:false,connected:false}
 if(origin!==site||!owner)return {...blank,note:'Sign in to see your YouTube library.'}
 const opts={credentials:'include',redirect:'error',cache:'no-store',referrerPolicy:'no-referrer',signal:AbortSignal.timeout(15000)} as const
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
 if(!info.configured||!info.connected)return {...blank,note:info.configured?'YouTube is not connected.':'YouTube libraries are unavailable here.'}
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
 return {...blank,connected:true,channel:info.channelTitle,next:page.next,stale:page.stale,
   rows:page.rows.map(r=>({key:r.key,id:r.id,title:r.title,detail:r.detail,video:r.playable?r.videoId:''}))}
}
