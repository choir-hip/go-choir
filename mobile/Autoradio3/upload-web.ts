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
