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
function present(frame:HTMLImageElement|HTMLIFrameElement,bytes:Uint8Array<ArrayBuffer>,mime:string){
  const slot=(mime==='application/pdf'?'pdf-slot-':'picture-slot-')+(++nextSlot)
  const selector='[data-testid="'+slot+'"]'
  const attach=(retry:boolean)=>{
    const host=document.querySelector<HTMLElement>(selector)
    if(!host){
      if(retry)requestAnimationFrame(()=>attach(false))
      return
    }
    frame.referrerPolicy='no-referrer'
    frame.style.cssText='display:block;border:0;width:100%;height:100%;object-fit:contain'
    const url=URL.createObjectURL(new Blob([bytes],{type:mime}))
    frame.src=url
    const release=()=>{
      observer.disconnect()
      window.removeEventListener('pagehide',release)
      frame.remove()
      URL.revokeObjectURL(url)
    }
    const observer=new MutationObserver(()=>{
      if(!host.isConnected||!host.matches(selector))release()
    })
    try{
      const root=host.shadowRoot??host.attachShadow({mode:'open'})
      frame.onerror=()=>{
        if(host.isConnected)root.replaceChildren(document.createTextNode('Preview unavailable. Download the original.'))
        release()
      }
      root.replaceChildren(frame)
      observer.observe(document.body,{subtree:true,childList:true,attributes:true,attributeFilter:['data-testid']})
      window.addEventListener('pagehide',release,{once:true})
    }catch{release()}
  }
  requestAnimationFrame(()=>attach(true))
  return slot
}
