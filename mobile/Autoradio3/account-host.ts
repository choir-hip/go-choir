// Browser cookie sessions do not represent a native account.
export async function webAccount(op:string,email:string,owner:string){
  return {state:'unavailable',owner:'',message:'Browser session required.'}
}
export function browserOrigin(){return ''}
export function selectedPassage(){return ""}
