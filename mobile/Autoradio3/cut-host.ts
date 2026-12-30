// A publisher enclosure is already playable. Only the native Deck can
// verify an excerpt or render speech. Never substitute unverified audio.
import {episodeMedia} from './shows.ts'
export {playableClip} from './playable-clip.ts'

export async function readCut(record:string,key:string,_words='',_voice='heart'){
  const url=episodeMedia(record)
  return {key,url,seconds:0,reason:url?'':'Native audio unavailable.'}
}

export const samples={read:readCut,dispose(){}}
