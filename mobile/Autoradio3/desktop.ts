// A reload hint carries addresses only. Never serialize a LibraryVisit:
// labels, file paths, mail keys and arbitrary navigation trails are private.
export type Visit={slot:number,label:string,address:string,generation:number,area:string,owner:string,computer:string,trail:string[]}
export type Desktop={owner:string,computer:string,visits:Visit[],order:string[],minimized:string[],maximized:string[],desk:boolean,serial:number}
const roots=['Mail','Files','My notebook','Textures','Imported documents']
const limit=16384
export function emptyDesktop():Desktop{
  return {owner:'',computer:'',visits:[],order:[],minimized:[],maximized:[],desk:false,serial:0}
}
export function unpackDesktop(raw:string,owner:string):Desktop{
  if(!raw||raw.length>limit)return emptyDesktop()
  try{
    const data=JSON.parse(raw)
    if(data.owner!==owner||typeof data.computer!=='string'||!Array.isArray(data.visits))return emptyDesktop()
    const result={...emptyDesktop(),owner,computer:data.computer,desk:data.desk===true}
    const names=new Set(['home','paper','reader','shows'])
    if(result.desk)names.add('Choir Desk')
    const documents=new Set<string>()
    for(const row of data.visits){
      if(!owner||!data.computer||!row||!roots.includes(row.area))continue
      const {slot,area,doc}=row
      if(!Number.isSafeInteger(slot)||slot<0||slot>=Number.MAX_SAFE_INTEGER)continue
      if(slot && (area!=='Textures'||typeof doc!=='string'||!/^doc:[A-Za-z0-9_-]+$/.test(doc)||documents.has(doc)))continue
      const address=slot?'document-'+slot:area
      if(names.has(address))continue
      names.add(address)
      if(slot)documents.add(doc)
      result.serial=Math.max(result.serial,slot)
      result.visits.push({slot,area,address,owner,computer:data.computer,label:slot?'Texture':'',generation:0,trail:slot?[doc]:[]})
    }
    const allowed=(list:unknown)=>Array.isArray(list)?Array.from(new Set<string>(list.filter(n=>names.has(n)))):[]
    result.order=allowed(data.order)
    result.minimized=allowed(data.minimized)
    result.maximized=allowed(data.maximized).filter(name=>result.order.includes(name))
    return result
  }catch{return emptyDesktop()}
}
export function packDesktop(owner:string,computer:string,windows:Visit[],order:string[],minimized:string[],desk:boolean,maximized:string[]=[]){
  if(!owner&&windows.some(v=>v.owner!=="" || v.computer!==""))return ''
  const visits=windows.filter(v=>v.owner===owner&&v.computer===computer&&roots.includes(v.area))
    .map(v=>({area:v.area,slot:v.slot,doc:v.slot?v.trail[0]:''}))
  const clean=unpackDesktop(JSON.stringify({owner,computer,visits,order,minimized,desk,maximized}),owner)
  if(!clean.visits.length){
    // Public frames have no dependency on a private computer selection.
    clean.computer=''
    if(!clean.desk&&!clean.minimized.length&&!clean.maximized.length&&clean.order.length<2)return ''
  }
  return JSON.stringify({...clean,visits:clean.visits.map(({area,slot,trail})=>({area,slot,doc:trail[0]}))})
}
