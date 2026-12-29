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

function rise(direction){
 const timing=trayTiming(direction).match(/"tRise(In|Out) (\d+)ms ([^"]+) both"/)
 const offset=transitions.split('keyframes tRise'+direction+'\n')[1]?.split('\n')[0].match(/translate="([^"]+)"/)
 if(!timing || timing[1]!==direction || !offset)throw Error('Check tray rise '+direction)
 return {ms:timing[2],curve:timing[3],offset:offset[1]}
}
export const riseIn=rise('In'), riseOut=rise('Out')
export function trayExitDuration(){
 return '(reduced ? '+fadeOut.ms+' : '+riseOut.ms+')'
}
