// Native controls have no CSS background-image bridge.
export function paintControls(id:string,paper:string,paper2:string,inks:string,reduced:boolean):void{}

// The embedded web player requires an iframe. Other hosts use the watch link.
export function mountVideo(_src:string,_playing:boolean,_sequence:number,_visible:boolean){}

// Native hosts have no browser tab to reload.
export function takeDesktop():string{return ''}
export function storeDesktop(_raw:string):void{}
