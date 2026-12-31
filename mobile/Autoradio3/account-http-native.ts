// Exact's native worker accepts HTTP only from a sent mutation. The account
// client sends JSON with plain header records and reads only status/text/json.
import { fetch as request } from 'exact:http'

export const accountHTTP = (async (url: string, init: RequestInit = {}) => {
  if (typeof url !== "string" || !url.startsWith('https://choir.news/') || (init.body != null && typeof init.body !== 'string'))
    throw Error('Unsupported account request')
  const reply = request(url, {
    method: init.method ?? 'GET',
    headers: (init.headers ?? {}) as Record<string, string>,
    body: init.body ?? undefined,
  })
  const bytes = new Uint8Array(reply.body)
  const text = new TextDecoder().decode(bytes)
  const headers = { get: (name: string) => name.toLowerCase() === 'date' ? reply.headers.date ?? null :
    name === 'content-length' ? String(bytes.length) : name === 'content-type' ? reply.headers['content-type'] ?? null : null }
  // Exact already buffered the reply. Expose one chunk to shared readers.
  let done = false
  const reader = {
    async read() {
      if (done) return {done:true}
      done = true
      return {done:false, value:bytes}
    },
    async cancel() { done = true },
    releaseLock() {},
  }
  const body = {getReader: () => reader, cancel:reader.cancel}
  return { body, status: reply.status, ok: reply.status >= 200 && reply.status < 300, headers, arrayBuffer: async () => bytes.buffer, text: async () => text, json: async () => JSON.parse(text) }
}) as unknown as typeof fetch

// Public directory requests never take headers from the account client.
export async function publicDirectory(url: string) {
  if (url !== 'https://choir.news/api/platform/podcast-popular?limit=30' && !url.startsWith('https://itunes.apple.com/search?')) throw Error('Unexpected directory URL')
  const reply = request(url, {method:'GET'})
  return {ok:reply.status===200, text:async()=>new TextDecoder().decode(new Uint8Array(reply.body))}
}
