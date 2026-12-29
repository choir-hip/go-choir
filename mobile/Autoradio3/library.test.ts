import {test,expect} from 'bun:test'
import {workspace} from './workspace.ts'
import {packageChange} from './package-change.ts'
const origin='https://choir.news',id='f'.repeat(64),prior='a'.repeat(64)
function fixture(){
 const state={owner:'a',computer:'c',prior:'',status:201,release:id,track:'maker'}
 const posts:any[]=[]
 const request=async(url:any,opts?:RequestInit)=>{
  const path=new URL(url).pathname
  if(path==='/auth/session')return Response.json({authenticated:true,user:{id:state.owner}})
  if(path==='/api/compute/status')return Response.json({computers:[{current:true,computer_id:state.computer}]})
  expect(new Headers(opts?.headers).get('X-Choir-Computer')).toBe('c')
  if(path==='/api/catalog/packages')return Response.json({packages:[{package:'Notes',track:'maker',head_release_id:id,head_description:'Write'}]})
  if(path==='/api/catalog/releases/'+id)return Response.json({release_id:state.release,record:{package:{name:'Notes'},track:state.track},listing:{record_id:id,state:'listed',track:'maker',seq:2},facts:{recorded:true,ceiling:[{grant:'ui.net.egress',args:['example.org']}]}})
  if(path!=='/api/computers/c/packages/installs')throw Error(path)
  if(opts?.method==='POST'){
   posts.push(JSON.parse(String(opts.body)))
   if(!state.status)throw Error('Lost reply')
   return Response.json({},{status:state.status})
  }
  return Response.json({installs:state.prior?[{owner_id:'a',computer_id:'c',release_id:state.prior,package:'Notes',publisher_track:'maker',action:'install',patch_matches_release:true}]:[]})
 }
 const read=(key='')=>workspace(request,origin)('a','c','Library',key)
 const change=(key:string,op:string)=>packageChange(request,origin,'a','c',key,op)
 return {state,posts,read,change}
}
test('release, track, prior install and owner are checked on explicit change',async()=>{
 const {state,posts,read,change}=fixture()
 const key=(await read()).rows[0].key
 expect((await read(key)).body).toContain('example.org')
 state.release=prior
 await expect(read(key)).rejects.toThrow()
 state.release=id;state.track='other'
 expect(await change(key,'install')).toBe('refused')
 state.track='maker';state.owner='b'
 expect(await change(key,'install')).toBe('refused')
 state.owner='a';state.computer='d'
 expect(await change(key,'install')).toBe('refused')
 state.computer='c';state.prior=prior
 expect(await change(key,'install')).toBe('refused')
 expect(posts).toHaveLength(0)
 const update=(await read()).rows.find(r=>r.title==='Notes'&&r.detail.includes('Update'))!
 state.status=202
 expect(await change(update.key,'update')).toBe('review')
 expect(posts).toEqual([{release_id:id,action:'install'}])
})
test('unlisted installed release remains removable, lost reply never replays',async()=>{
 const {state,posts,read,change}=fixture()
 state.prior=prior
 const key=(await read()).rows.find(r=>r.detail.includes('Installed'))!.key
 expect((await read(key)).body).toContain('Notes')
 state.status=0
 expect(await change(key,'uninstall')).toBe('unknown')
 expect(posts).toEqual([{release_id:prior,action:'uninstall'}])
})
