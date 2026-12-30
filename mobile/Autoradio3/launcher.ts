import {localHits,type Hit} from '../AutoradioLab/launcher-model.ts'
import {searchPaper,corpusRows,corpusNote,normalizeQuery} from '../AutoradioLab/archive-search.ts'
import {publicationRoute,verifiedRevision} from './publication-route.ts'
import {waitDelay,withDeadline} from './timeout-host.ts'

type Page={address:string,title:string}
type Story={route:{bare:string,permalink:string},latest_revision:number,title:string,dek:string,section?:string|null,entities?:{label:string}[]|null}
const apps=['Autoradio','Autopaper','Shows','Mail','Files','Textures','My notebook','Imported documents','Choir Desk','Settings']
const address=(name:string)=>name==='Autoradio'?'home':name==='Autopaper'?'paper':name==='Shows'?'shows':name
const places=apps.map(name=>({name,address:address(name),slug:name,line:name==='Shows'?'Podcasts':name==='Autopaper'?'Paper':''}))
export function localPages(q:string,open:Page[],recent:Page[],stories:Story[]){
 return localHits(q,open,places,recent,stories.filter(s=>verifiedRevision(s.route.bare,s.route.permalink,s.latest_revision)>0).map(s=>({
   title:s.title,route:s.route.permalink,dek:s.dek||'',section:s.section||'',entities:(s.entities??[]).map(e=>e.label)
 })))
}

let generation=0
export async function archive(raw:string,get:typeof fetch=fetch,pause=350){
 const mine=++generation,q=normalizeQuery(raw)
 const empty={query:'',note:'',hits:[] as Hit[]}
 if(!q)return empty
 await waitDelay(pause)
 if(mine!==generation)return empty
 const result=await searchPaper(q,async(path,params)=>{
   const res=await get('https://choir.news'+path+'?'+new URLSearchParams(params),{credentials:'omit',referrerPolicy:'no-referrer',redirect:'error',...withDeadline(8000)})
   if(!res.ok)throw Error('Search unavailable')
   return res.json()
 })
 if(mine!==generation)return empty
 const hits=corpusRows(result.hits.filter(row=>publicationRoute.test(row.route)),[])
 return {query:raw,note:result.state==='failed'?corpusNote(result,hits.length>0):'',hits}
}
