import fs from 'node:fs'
export const transitions=fs.readFileSync(new URL('../AutoradioLab/transitions.contract',import.meta.url),'utf8')
export function trayTiming(direction){
 const line=transitions.split('\n').find(l=>l.startsWith('fn tRise'+direction+'Of('))
 const arms=line?.match(/ = still \? ("[^"]+") : ("[^"]+")$/)
 if(!arms)throw Error('Check tray timing '+direction)
 return '(reduced ? '+arms[1]+' : '+arms[2]+')'
}
function fade(direction){
 const match=trayTiming(direction).match(/"tFade(In|Out) (\d+)ms (ease-in|ease-out) both"/)
 if(!match || match[1]!==direction)throw Error('Check reduced tray '+direction)
 return {ms:match[2],animation:match[0],transition:'opacity '+match[2]+'ms '+match[3]}
}
export const fadeIn=fade('In'), fadeOut=fade('Out')

export function trayExitDuration(){
 const rise=trayTiming('Out').match(/"tRiseOut (\d+)ms ease-in both"/)
 if(!rise)throw Error('Check tray rise duration')
 return '(reduced ? '+fadeOut.ms+' : '+rise[1]+')'
}
