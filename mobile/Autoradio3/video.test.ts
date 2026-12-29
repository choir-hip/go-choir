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
