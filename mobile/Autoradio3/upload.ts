// The final move is no-replace, even when another client races the list.
import {workspace,originalBytes} from './workspace.ts'
import {withDeadline} from './timeout-host.ts'
import {MEMORY_MAX,mimeOf,validName,encodePath,kindOf,maxBytes,join} from '../AutoradioLab/files-model.ts'
import {FOLDER,kindOfName,uniqueName} from '../AutoradioLab/imported-model.ts'
export function upload(request:typeof fetch,origin:string){
  return async(owner:string,computer:string,area:string,folder:string,file:File|null)=>{
    const result=(state:string)=>({state})
    if(!file)return result('cancelled')
    const safe=(name:string)=>validName(name)&&!name.includes('\\')
    if(!owner||!computer||!safe(file.name)||!folder.startsWith('/')||folder!=='/'&&!folder.slice(1).split('/').every(safe))return result('invalid')
    if(area!=='Files'&&(area!=='Imported documents'||!kindOfName(file.name)||folder!==FOLDER&&!folder.startsWith(FOLDER+'/')))return result('invalid')
    if(file.size>maxBytes(kindOf(file.name,false)))return result('large')
    const verify=()=>workspace(request,origin)(owner,computer,'scope','')
    const call=(method:string,path:string,body?:File|string)=>request(origin+'/api/files'+encodePath(path),{
      credentials:'include',redirect:'error',cache:'no-store',method,body,...withDeadline(120000),
      headers:{'X-Choir-Computer':computer,'Content-Type':method==='PUT'?'application/octet-stream':'application/json'}
    })
    let staged=false
    try{
      await verify()
      let list=await call('GET',folder)
      if(list.status===404&&area==='Imported documents'&&folder===FOLDER){
        await verify()
        const made=await call('POST',folder)
        if(!made.ok&&made.status!==409)return result('failed')
        list=await call('GET',folder)
      }
      if(!list.ok)return result('failed')
      const entries=await list.json()
      if(!Array.isArray(entries))return result('failed')
      const names=new Set<string>(entries.map(e=>e.name))
      const name=uniqueName(file.name,names)
      const temp='upload-'+crypto.randomUUID()+'.part'
      if(!safe(name)||names.has(temp)||temp===name||join(folder,name)==='/System/model-policy.toml')return result('invalid')
      await verify()
      staged=true
      const path=join(folder,temp)
      const put=await call('PUT',path,file)
      if(!put.ok||(await put.json()).status!=='updated')return result('check')
      await verify()
      const move=await call('PATCH',path,JSON.stringify({move_to:join(folder,name)}))
      if(!move.ok||(await move.json()).status!=='moved')return result('check')
      await verify()
      return result('done')
    }catch{return result(staged?'check':'failed')}
  }
}

export async function downloadOriginal(request:typeof fetch,origin:string,owner:string,computer:string,area:string,key:string){
  const path=key.slice(5)
  if(!computer||!key.startsWith('file:/')||path.includes('\\')||!path.slice(1).split('/').every(validName)||
    area!=='Files'&&(area!=='Imported documents'||!path.startsWith(FOLDER+'/')))throw Error('Invalid file')
  const verify=()=>workspace(request,origin)(owner,computer,'scope','')
  await verify()
  const reply=await request(origin+'/api/files'+encodePath(path),{credentials:'include',redirect:'error',cache:'no-store',
    ...withDeadline(120000),headers:{'X-Choir-Computer':computer}})
  const name=path.slice(path.lastIndexOf('/')+1)
  if(!/^attachment;/i.test(reply.headers.get('content-disposition')||'')){
    await reply.body?.cancel()
    throw Error('Not an attachment')
  }
  const bytes=await originalBytes(reply,Math.min(MEMORY_MAX,maxBytes(kindOf(name,false))))
  await verify()
  return {name,bytes}
}

export function pdfBytes(file:{name:string,bytes:Uint8Array<ArrayBuffer>}){
  if(!/\.pdf$/i.test(file.name)||!/^%PDF-\d\.\d/.test(new TextDecoder().decode(file.bytes.subarray(0,8))))throw Error('Not a PDF')
  return file.bytes
}

import {imageMime} from '../AutoradioLab/epub.ts'
export function pictureMime(file:{name:string,bytes:Uint8Array}){
  const type=imageMime(file.bytes)
  if(!type||type.mime!==mimeOf(file.name))throw Error('Not a supported picture')
  return type.mime
}

export function mediaMime(name:string){
 const kind=kindOf(name,false)
 if(kind!=='audio'&&kind!=='video')return ''
 if(/\.aac$/i.test(name))return 'audio/aac'
 if(/\.flac$/i.test(name))return 'audio/flac'
 const mime=mimeOf(name)
 return mime.startsWith(kind+'/')?mime:''
}
