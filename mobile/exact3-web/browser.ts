// Exact 3 web-storage.mjs accepts only direct children of data and cache.
// Encode every relative name, including literal percent signs, bijectively.
type FlatFiles = {
  atomicWriteFile(path: string, bytes: ArrayBuffer | Uint8Array): Promise<void>;
  readFile(path: string): Promise<ArrayBuffer>;
  readdir(path: string): Promise<string[]>;
  rm(path: string): Promise<void>;
};
function split(path: string) {
  const [scheme, area, ...parts] = path.split('/');
  if (scheme !== 'app:' || !['data','cache'].includes(area) ||
      parts.some(p => !p || p === '.' || p === '..' || /[\\\x00-\x1f\x7f]/.test(p))) throw new TypeError('Invalid app path');
  return {root: scheme + '/' + area, name: parts.join('/')};
}
function key(path: string) {
  const {root,name} = split(path);
  if (!name) throw new TypeError('Expected a file');
  return root + '/choir-' + encodeURIComponent(name);
}

export function browserFiles(flat: FlatFiles) {
  async function descendants(path: string) {
    const {root,name} = split(path);
    const prefix = name ? name+'/' : '';
    return (await flat.readdir(root)).filter(n => n.startsWith('choir-'))
      .flatMap(n => {
        try { return [decodeURIComponent(n.slice(6))]; } catch { return []; }
      }).filter(n => n.startsWith(prefix))
      .map(n => n.slice(prefix.length));
  }
  // Mail eviction needs modification order. Commit the timestamp and payload together.
  function recordAt(path:string) {
    return flat.readFile(key(path)).catch(error=>{
      if (error?.name === 'NotFoundError') throw Object.assign(new Error('No such file'),{code:'ENOENT'});
      throw error;
    });
  }
  const readFile = (path: string) => recordAt(path).then(record => record.slice(8));
  const writeFile = (path: string, bytes: ArrayBuffer | Uint8Array) => {
    const record = new Uint8Array(8 + bytes.byteLength);
    new DataView(record.buffer).setFloat64(0,Date.now());
    record.set(bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes),8);
    return flat.atomicWriteFile(key(path),record);
  };
  return {
    readFile, writeFile, atomicWriteFile: writeFile,
    async mkdir(path: string) { split(path); },
    async readdir(path: string) {
      return [...new Set((await descendants(path)).map(n => n.split('/')[0]))].sort();
    },
    async stat(path: string) {
      try {
        const record = await recordAt(path);
        if (record.byteLength < 8) return {size:0,modifiedMs:0};
        return {size:record.byteLength-8,modifiedMs:new DataView(record).getFloat64(0)};
      }
      catch (error) { if ((await descendants(path)).length) return {size:0,modifiedMs:0}; throw error; }
    },
    async rm(path: string) {
      const file = key(path);
      for (const child of await descendants(path)) await flat.rm(key(path+'/'+child));
      await flat.rm(file);
    },
    // Used only to quarantine a corrupt run sheet. Preserve the original if copying fails.
    async rename(from: string, to: string) {
      await writeFile(to,await readFile(from));
      await flat.rm(key(from));
    },
  };
}

export function webCredentials(api = globalThis.PublicKeyCredential, provider = globalThis.navigator?.credentials) {
  const unsupported = () => new DOMException('Browser passkeys unavailable','NotSupportedError');
  return {
    async get({publicKey}: {publicKey: PublicKeyCredentialRequestOptionsJSON}) {
      if (!api?.parseRequestOptionsFromJSON || !provider?.get) throw unsupported();
      const result = await provider.get({publicKey:api.parseRequestOptionsFromJSON(publicKey)});
      if (!result) throw new DOMException('No credential','NotAllowedError');
      if (typeof (result as PublicKeyCredential).toJSON !== 'function') throw unsupported();
      return (result as PublicKeyCredential).toJSON();
    },
    async create({publicKey}: {publicKey: PublicKeyCredentialCreationOptionsJSON}) {
      if (!api?.parseCreationOptionsFromJSON || !provider?.create) throw unsupported();
      const result = await provider.create({publicKey:api.parseCreationOptionsFromJSON(publicKey)});
      if (!result) throw new DOMException('No credential','NotAllowedError');
      if (typeof (result as PublicKeyCredential).toJSON !== 'function') throw unsupported();
      return (result as PublicKeyCredential).toJSON();
    },
  };
}
