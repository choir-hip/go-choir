// The browser file picker and microphone commands are only available on Web.
import {stageMail,type MailFile} from './mail-write.ts'
import {browserOrigin} from './account-host.ts'
import {chooseFile} from './upload-host.ts'
import {recordOp} from './record-host.ts'

export async function attachMail(attempt:number,owner:string,computer:string,files:MailFile[]){
  const result=await stageMail(fetch,browserOrigin())(owner,computer,files.length,files.reduce((sum,f)=>sum+f.size,0),await chooseFile())
  return {attempt,owner,computer,...result}
}

export async function takeCommand(key:string,owner:string,op:string,text:string):Promise<{state:string}>{return recordOp(key,owner,op,text)}
