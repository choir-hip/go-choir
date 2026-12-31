// Static Web bundles cannot import local modules. Match Exact KV's scope
// and key layout without opening storage at module import.
const scope='exact:kv:news.choir.autoradio.clean:'
export async function getItem({key}:{key:string,persistent:boolean}){return localStorage.getItem(scope+key)}
export async function setItem({key,value}:{key:string,value:string,persistent:boolean}){localStorage.setItem(scope+key,value);return true}
export async function removeItem({key}:{key:string,persistent:boolean}){localStorage.removeItem(scope+key)}
export async function listKeys({prefix}:{prefix:string,persistent:boolean}){
  return Object.keys(localStorage).filter(k=>k.startsWith(scope+prefix)).map(k=>k.slice(scope.length))
}
