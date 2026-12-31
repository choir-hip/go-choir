export const hasFileViewer = false
// File selection requires the platform document picker.
export async function chooseFile():Promise<File|null>{return null}
export function offerDownload(_name:string,_bytes:Uint8Array){throw Error('No browser download surface')}
export function presentPdf(_name:string,_bytes:Uint8Array):never{throw Error('PDF display requires a platform viewer')}
export function presentImage(_name:string,_bytes:Uint8Array,_mime:string):never{throw Error('Image display requires a platform viewer')}
// A host without inline raster slots keeps the chapter's alternative text.
export function presentPlates():string[]{return []}
export function presentMedia(_name:string,_bytes:Uint8Array,_mime:string):never{throw Error('Media requires a platform player')}

export function presentOriginal(_html:string):string{throw Error('Formatted mail needs an isolated browser frame')}
