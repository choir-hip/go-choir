// File selection requires the platform document picker.
export async function chooseFile():Promise<File|null>{return null}
export function offerDownload(_name:string,_bytes:Uint8Array){throw Error('No browser download surface')}
export function presentPdf(_name:string,_bytes:Uint8Array){throw Error('PDF display requires a platform viewer')}
