import {normalizeResolved} from './story-cache.ts'
import {getItem,setItem,removeItem,listKeys} from './edition-kv.ts'
import {prefix,workPrefix,editionStep,readEdition,readArticle} from './edition-cache.ts'
import {accountHTTP as request} from './account-http.ts'

const store={
  get:(key:string)=>getItem({key,persistent:!key.startsWith(workPrefix)}),
  async set(key:string,value:string){if(!await setItem({key,value,persistent:!key.startsWith(workPrefix)})) throw Error('Save failed')},
  async remove(key:string){await removeItem({key,persistent:!key.startsWith(workPrefix)})},
  keys:()=>listKeys({prefix,persistent:true}),
}
export async function savePage(cursor:string){
  return editionStep(store,async path=>{
    const reply=await request('https://choir.news'+path,{credentials:'omit',redirect:'error'})
    return {status:reply.status,vary:reply.headers.get('vary')??'',cookie:reply.headers.get('set-cookie')??'',control:reply.headers.get('cache-control')??'',value:reply.status===200?await reply.json():null}
  },cursor)
}
export async function savedPage(section:string){return readEdition(store,section)}
export async function savedRaw(route:string){return readArticle(store,route)}
export async function savedStory(route:string){return normalizeResolved(await savedRaw(route))}
