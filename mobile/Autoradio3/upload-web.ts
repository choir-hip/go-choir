export const hasFileViewer = true
// The pinned Web renderer does not yet admit input type=file. Never
// serialize a selected file into the view model or store its contents.
export function chooseFile():Promise<File|null>{
  return new Promise((resolve,reject)=>{
    const input=document.createElement('input')
    input.type='file'
    input.onchange=()=>resolve(input.files?.item(0)??null)
    input.oncancel=()=>resolve(null)
    try{input.showPicker?input.showPicker():input.click()}catch(error){reject(error)}
  })
}

// Object URLs and download dispositions are browser-only. Do not navigate
// the page to user-controlled HTML or pass the bytes through Exact state.
export function offerDownload(name:string,bytes:Uint8Array<ArrayBuffer>){
  const href=URL.createObjectURL(new Blob([bytes],{type:'application/octet-stream'}))
  try{
    const a=document.createElement('a')
    a.href=href
    a.download=name
    a.click()
  }finally{setTimeout(()=>URL.revokeObjectURL(href),30000)}
}

// Chromium refuses a PDF in Exact's sandboxed external-page preview.
// Own only an empty slot's shadow tree. No remote or caller-supplied URL
// enters this viewer, and its private bytes never enter the Exact model.
let nextSlot=0
export function presentPdf(name:string,bytes:Uint8Array<ArrayBuffer>){
  const frame=document.createElement('iframe')
  frame.title=name
  return present(frame,bytes,'application/pdf')
}
export function presentImage(name:string,bytes:Uint8Array<ArrayBuffer>,mime:string){
  const image=document.createElement('img')
  image.alt=name
  return present(image,bytes,mime)
}
// Media stays in a browser-owned player. The contract controls which
// visible, foreground slot may play, even during Radio and tray changes.
export function presentMedia(name:string,bytes:Uint8Array<ArrayBuffer>,mime:string){
  const player=document.createElement(mime.startsWith('video/')?'video':'audio')
  if(player instanceof HTMLVideoElement)player.playsInline=true
  player.controls=true
  player.preload='metadata'
  player.setAttribute('aria-label',name)
  return present(player,bytes,mime)
}
// Exact Web has no srcdoc binding. Keep the original in an opaque,
// scriptless frame with no URL, remote loads or persisted copy.
export function presentOriginal(html:string){
  const frame=document.createElement('iframe')
  frame.title='Original message'
  frame.setAttribute('sandbox','')
  frame.referrerPolicy='no-referrer'
  frame.srcdoc=html
  return present(frame,null,'text/html')
}
function present(frame:HTMLImageElement|HTMLIFrameElement|HTMLMediaElement,bytes:Uint8Array<ArrayBuffer>|null,mime:string){
  const player=frame instanceof HTMLMediaElement?frame:null
  const slot=(!bytes?'mail-slot-':player?'media-slot-':mime==='application/pdf'?'pdf-slot-':'picture-slot-')+(++nextSlot)
  const selector='[data-testid="'+slot+'"]'
  const attach=(retry:boolean)=>{
    const host=document.querySelector<HTMLElement>(selector)
    if(!host){
      if(retry)requestAnimationFrame(()=>attach(false))
      return
    }
    if('referrerPolicy' in frame)frame.referrerPolicy='no-referrer'
    frame.style.cssText='display:block;border:0;width:100%;height:100%;object-fit:contain'
    const url=bytes?URL.createObjectURL(new Blob([bytes],{type:mime})):''
    if(url)frame.src=url
    const pausePlayer=()=>player?.pause()
    const guard=()=>{
      if(player && (!document.hasFocus() || document.hidden || host.closest('[inert]')))player.pause()
    }
    const release=()=>{
      if(player){
        document.removeEventListener('visibilitychange',guard)
        window.removeEventListener("blur",pausePlayer)
        player.onplay=null
        player.onerror=null
        player.pause()
        player.removeAttribute('src')
        player.load()
      }
      observer.disconnect()
      window.removeEventListener('pagehide',release)
      frame.remove()
      if(url)URL.revokeObjectURL(url)
    }
    const observer=new MutationObserver(()=>{
      if(!host.isConnected||!host.matches(selector))release()
      else guard()
    })
    try{
      const root=host.shadowRoot??host.attachShadow({mode:'open'})
      frame.onerror=()=>{
        if(host.isConnected)root.replaceChildren(document.createTextNode(bytes?'Preview unavailable. Download the original.':'Original unavailable. Return to plain text.'))
        release()
      }
      if(player){
        // Media events do not cross the preview shadow root.
        player.onplay=()=>{
          guard()
          if(!player.paused)document.dispatchEvent(new Event('choir-preview-playing'))
        }
        document.addEventListener('visibilitychange',guard)
        window.addEventListener("blur",pausePlayer)
      }
      root.replaceChildren(frame)
      observer.observe(document.body,{subtree:true,childList:true,attributes:true,attributeFilter:player?['data-testid','inert']:['data-testid']})
      window.addEventListener('pagehide',release,{once:true})
    }catch{release()}
  }
  requestAnimationFrame(()=>attach(true))
  return slot
}

// A chapter owns a single observer and one object URL per distinct raster.
// The shared parser supplies only signature-checked, book-local pictures.
export function presentPlates(plates:import('./workspace.ts').Plate[]){
  const slots=plates.map(()=>'plate-'+(++nextSlot))
  const attach=(retry:boolean)=>{
    const hosts=slots.map(slot=>document.querySelector<HTMLElement>('[data-testid="'+slot+'"]'))
    if(hosts.some(host=>!host)){
      if(retry)requestAnimationFrame(()=>attach(false))
      return
    }
    const urls=new Map<Uint8Array,string>()
    const release=()=>{
      observer.disconnect()
      window.removeEventListener('pagehide',release)
      for(const url of urls.values())URL.revokeObjectURL(url)
      urls.clear()
    }
    const observer=new MutationObserver(()=>{
      if(!hosts[0]?.isConnected||hosts[0].dataset.testid!==slots[0])release()
    })
    try{
      plates.forEach(({alt,image},i)=>{
        let url=urls.get(image.bytes)
        if(!url){
          url=URL.createObjectURL(new Blob([image.bytes as Uint8Array<ArrayBuffer>],{type:image.mime}))
          urls.set(image.bytes,url)
        }
        const host=hosts[i]!
        const root=host.shadowRoot??host.attachShadow({mode:'open'})
        const img=document.createElement('img')
        img.alt=alt
        img.loading='lazy'
        img.decoding='async'
        img.style.cssText='display:block;max-width:100%;max-height:75vh;margin:auto;object-fit:contain'
        img.onerror=()=>{if(root.firstChild===img)root.replaceChildren(document.createTextNode(alt||'Image unavailable.'))}
        img.src=url
        root.replaceChildren(img)
      })
      observer.observe(document.body,{subtree:true,childList:true,attributes:true,attributeFilter:['data-testid']})
      window.addEventListener('pagehide',release,{once:true})
    }catch{release()}
  }
  requestAnimationFrame(()=>attach(true))
  return slots
}
