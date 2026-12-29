// Failures: leaking lists after an account switch, treating an invalid
// URL as a query, fetching on every keypress, losing the server cursor.
import {test,expect} from 'bun:test'
import {videoShelf,videoInput} from './video.ts'
test('links preserve the requested time and non-video URLs stay inert',()=>{
 expect(videoInput('https://youtu.be/abcdefghijk?t=47').start).toBe(47)
 expect(videoInput('https://example.org/abcdefghijk').query).toBe('')
 expect(videoInput('  Morning news  ').query).toBe('Morning news')
})
test('account-checked pages use Choir cursors and do not expose switched results',async()=>{
 let switched=false,checks=0
 const get=async(url:string,init:RequestInit)=>{
   const u=new URL(url)
   expect(u.origin).toBe('https://choir.news')
   expect(init.credentials).toBe('include')
   if(u.pathname==='/auth/session')return Response.json({authenticated:true,user:{id:++checks>1&&switched?'other':'me'}})
   if(u.pathname.endsWith('/status'))return Response.json({configured:true,connected:true})
   expect(u.pathname).toBe('/api/platform/youtube/search')
   expect(u.searchParams.get('q')).toBe('rain')
   expect(u.searchParams.get('page_token')).toBe('second')
   return Response.json({items:[{video_id:'abcdefghijk',title:'Rain'}],next_page_token:'third'})
 }
 const load=()=>videoShelf('https://choir.news','me','YouTube','rain','','second',get)
 const page=await load()
 expect(page.rows[0].title).toBe('Rain')
 expect(page.rows[0].video).toBe('abcdefghijk')
 expect(page.next).toBe('third')
 checks=0;switched=true
 await expect(load()).rejects.toThrow()
})

import {channelSession} from './video.ts'
test('consent requires an inspected channel, is single use even on loss and stays with its owner',async()=>{
 const calls:string[]=[]
 const get=async(url:string,init:RequestInit)=>{
  const path=new URL(url).pathname.split('/').at(-1)!
  calls.push(path)
  expect(new Headers(init.headers).get('X-Choir-Expected-Owner')).toBe('listener')
  if(path==='start')return Response.json({authorize_url:'https://accounts.google.com/authorize',session_binding:'bound'})
  if(path==='inspect')return Response.json({channel_id:'id',channel_title:'Garden'})
  expect(JSON.parse(String(init.body))).toEqual({session_binding:'bound',handle:'opaque',confirm_channel_id:'id'})
  throw Error('lost')
 }
 const act=channelSession(get as typeof fetch)
 const submit=(op:string,owner='listener')=>act('https://choir.news',owner,op,'opaque',3)
 expect((await submit('start')).step).toBe('opened')
 await submit('inspect','other')
 await submit('redeem')
 expect(calls).toEqual(['start'])
 await submit('start')
 expect((await submit('inspect')).title).toBe('Garden')
 expect((await submit('redeem')).step).toBe('unknown')
 await submit('redeem')
 expect(calls).toEqual(['start','start','inspect','redeem'])
})
