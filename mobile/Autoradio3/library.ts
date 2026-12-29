// Address a particular release, including the install seen on this shelf.
// A withdrawn app can be removed without reading the catalog release.
const digest=(id:unknown)=>typeof id==='string'&&/^[a-f0-9]{64}$/.test(id)
const text=(s:unknown)=>typeof s==='string'&&!!s.trim()
const refuse=():never=>{throw Error('Refresh the Library')}
type Item={title:string,detail:string,key:string}
const installsPath=(computer:string)=>'/api/computers/'+encodeURIComponent(computer)+'/packages/installs'
type Current={release_id:string,publisher_track?:string,package:string}
export async function shelf(json:(path:string)=>Promise<any>,owner:string,computer:string,key:string){
 const data=await json(installsPath(computer))
 if(!Array.isArray(data?.installs))return refuse()
 const current=new Map<string,Current>(),rows:Item[]=[]
 const page={title:'Library',body:'',rows}
 for(const item of data.installs){
   if(item?.owner_id!==owner||item.computer_id!==computer)return refuse()
   if(item.action==='uninstall'||item.patch_matches_release!==true)continue
   if(!digest(item.release_id)||!text(item.package)||current.has(item.package))return refuse()
   current.set(item.package,item)
 }
 if(!key){
   for(const [name,item] of current)rows.push({title:name,detail:'Installed · '+(item.publisher_track||'On this computer'),key:JSON.stringify(['uninstall',name,item.publisher_track||'',item.release_id,item.release_id])})
   const feed=await json('/api/catalog/packages').catch(()=>null)
   if(!Array.isArray(feed?.packages)){
     if(!current.size)return refuse()
     page.body='Catalog unavailable. Showing installed packages.'
     return page
   }
   const seen=new Set<string>()
   for(const pkg of feed.packages){
     const id=pkg?.head_release_id,name=pkg?.package,track=pkg?.track
     if(!digest(id)||!text(name)||!text(track)||seen.has(id))continue
     seen.add(id)
     const old=current.get(name)
     if(old?.release_id===id)continue
     const op=old?'update':'install'
     const label=old?(old.publisher_track===track?'Update':'Different publisher'):'Available'
     rows.push({title:name,detail:[label,track,pkg.head_description].filter(text).join(' · '),key:JSON.stringify([op,name,track,id,old?.release_id||''])})
   }
   return page
 }
 const parts=JSON.parse(key)
 if(!Array.isArray(parts)||parts.length!==5)return refuse()
 const [op,name,track,id,prior]=parts,old=current.get(name)
 if(!text(name)||!digest(id)||(old?.release_id||'')!==prior)return refuse()
 page.title=name
 if(op==='uninstall'){
   if(!old||id!==prior||track!==(old.publisher_track||''))return refuse()
   page.body=name+' is installed on this computer.'+(track?'\nPublisher · '+track:'')
   rows.push({title:'Remove '+name,detail:'',key:op})
   return page
 }
 if(op!==(old?'update':'install')||id===prior||!text(track))return refuse()
 const release=await json('/api/catalog/releases/'+id)
 const {listing,record,facts}=release
 if(release.release_id!==id||listing?.record_id!==id||listing.track!==track||record?.track!==track||record.package?.name!==name||!['listed','owner_listed'].includes(listing.state))return refuse()
 const lines=[name+' · Version '+listing.seq,'Publisher · '+track]
 if(old&&old.publisher_track!==track)lines.push('This replaces an installed app from another or unverified publisher.')
 if(facts?.recorded!==true)lines.push('This release predates recorded permission details.')
 else{
   if(!Array.isArray(facts.ceiling))return refuse()
   lines.push(facts.ceiling.length?'Requested permissions':'No permissions requested.')
   for(const grant of facts.ceiling){
     const args=grant?.args??[]
     if(!text(grant?.grant)||!Array.isArray(args)||!args.every(text))return refuse()
     lines.push([grant.grant,...args].join(' · '))
   }
 }
 page.body=lines.join('\n')
 rows.push({title:(old?'Update ':'Install ')+name,detail:'',key:op})
 return page
}
