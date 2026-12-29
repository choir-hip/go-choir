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
