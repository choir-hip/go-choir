// Failures: nested mail hidden from wipe, path aliasing, wrong credential
// envelope, silently accepting an unavailable platform authenticator.
import {expect,test} from 'bun:test';
import { browserFiles, webCredentials } from './browser.ts';

test('flat Exact storage lists nested files and keeps lookalike names separate',async()=>{
  const files = new Map<string,Uint8Array>();
  const fs = browserFiles({
    async atomicWriteFile(path,bytes){ expect(path.split('/')).toHaveLength(3); files.set(path,new Uint8Array(bytes)); },
    async readFile(path){const bytes=files.get(path); if(!bytes) throw Error('missing'); return bytes.slice().buffer;},
    async readdir(root){return [...files.keys()].filter(k=>k.startsWith(root+'/')).map(k=>k.split('/')[2]);},
    async rm(path){files.delete(path);},
  });
  const mail='app:/data/mail/msg-1';
  await fs.atomicWriteFile(mail,new Uint8Array([1]));
  await fs.atomicWriteFile('app:/data/mail%2Fmsg-1',new Uint8Array([2]));
  expect(await fs.readdir('app:/data/mail')).toEqual(['msg-1']);
  expect((await fs.stat(mail)).size).toBe(1);
  expect((await fs.stat(mail)).modifiedMs).toBeGreaterThan(0);
  expect([...new Uint8Array(await fs.readFile(mail))]).toEqual([1]);
  await fs.rm(mail);
  expect(await fs.readdir('app:/data/mail')).toEqual([]);
  expect(files.size).toBe(1);
  expect(()=>fs.readFile('app:/data/../other')).toThrow();
});

test('credential JSON crosses the browser boundary once',async()=>{
  const api = {parseRequestOptionsFromJSON:(x:unknown)=>({challenge:x})};
  const credentials = webCredentials(api as never,{get:async ({publicKey}:any)=>({toJSON:()=>({id:publicKey.challenge})})} as never);
  expect(await credentials.get({publicKey:'challenge'})).toEqual({id:'challenge'});
  await expect(credentials.create({publicKey:{}})).rejects.toMatchObject({name:'NotSupportedError'});
});

test('absence, corrupt records and invalid keys stay isolated',async()=>{
  const missing=async()=>{throw new DOMException('File does not exist','NotFoundError');};
  const fs=browserFiles({readFile:async path=>path.endsWith('short')?new ArrayBuffer(2):missing(),
    readdir:async()=>['choir-%xx','choir-short'],rm:async()=>{},atomicWriteFile:async()=>{}});
  const path='app:/data/missing';
  for (const op of [()=>fs.readFile(path),()=>fs.stat(path),()=>fs.rename(path,'app:/data/quarantine')])
    await expect(op()).rejects.toMatchObject({code:'ENOENT'});
  expect(await fs.readdir('app:/data')).toEqual(['short']);
  expect((await fs.stat('app:/data/short')).size).toBe(0);
  expect(()=>fs.readFile('app:/data/\x7f')).toThrow();
});
test('older passkey implementations fail as unsupported',async()=>{
  const api={parseRequestOptionsFromJSON:()=>({}),parseCreationOptionsFromJSON:()=>({})};
  const provider={get:async()=>({}),create:async()=>({})};
  const web=webCredentials(api as never,provider as never);
  for (const op of [web.get,web.create]) await expect(op({publicKey:{} as never})).rejects.toMatchObject({name:'NotSupportedError'});
});
