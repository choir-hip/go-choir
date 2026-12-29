import type { Storage } from './app.contract.d.ts';
import { accountGeneration, authedBytes, authedJSON, HTTPError, writeCurrent } from './api.ts';
import { emptyKept, KEPT_FILE, validHandle, type Net, type Kept } from './takes-model.ts';
export * from './takes-model.ts';

export async function loadKept(storage: Storage | undefined): Promise<Kept> {
  if (!storage) return emptyKept();
  try {
    const o = JSON.parse(new TextDecoder().decode(await storage.fs.readFile(KEPT_FILE)));
    return { ids: Array.isArray(o.ids) ? o.ids.filter((x: unknown): x is string => typeof x === 'string') : [], handle: typeof o.handle === 'string' ? o.handle : '',
      muted: Array.isArray(o.muted) ? o.muted.filter((x: unknown): x is string => typeof x === 'string' && validHandle(x)) : [] };
  } catch { return emptyKept(); }
}
/** True when the file is there. The write is held to the account generation like every moved store's (api.ts writeCurrent): `gen` is the generation the DATA belongs to (the overlay's), so a write
 * begun for an account that has since been wiped is refused, and one that lands after the generation moved is removed again. */
export async function saveKept(storage: Storage | undefined, k: Kept, gen: number = accountGeneration()): Promise<boolean> {
  return writeCurrent(gen, storage, KEPT_FILE, new TextEncoder().encode(JSON.stringify({ ids: [...k.ids].sort(), handle: k.handle, muted: k.muted })));
}
/** Sign-out: the ids, the handle and the muted voices are the account's. */
export async function wipeKept(storage: Storage | undefined): Promise<void> { if (!storage) return; try { await storage.fs.rm(KEPT_FILE); } catch { /* absent */ } }
/** The production Net over the signed-in seam (api.ts): a refusal arrives as an HTTPError carrying its status and the server's short `error` string.
 * The seam passes a Uint8Array body through as it is (api.ts send), so the multipart upload goes with its own content type. */
export const seamNet: Net = async (method, path, o = {}) => {
  try {
    if (o.body !== undefined || path.endsWith('/audio')) {
      const r = await authedBytes(path, { method, query: o.query, body: o.body, headers: o.contentType ? { 'Content-Type': o.contentType } : undefined });
      let json: unknown = null;
      try { json = JSON.parse(new TextDecoder().decode(r.bytes)); } catch { /* audio is not JSON */ }
      return { status: 200, json, bytes: r.bytes };
    }
    const r = await authedJSON(path, { method, query: o.query });
    return { status: 200, json: r.body, bytes: new Uint8Array() };
  } catch (e) {
    if (e instanceof HTTPError) return { status: e.status, json: { error: e.message.replace(/^(?:HTTP \d+|\d+: rate limited|\d+: the key lacks the scope for \S+|\d+)(?:: )?/, '') }, bytes: new Uint8Array() };
    throw e;
  }
};
