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
  const text = new TextDecoder().decode(new Uint8Array(reply.body))
  return { status: reply.status, headers: {get: (key:string) => key === 'cache-control' ? reply.headers['cache-control'] ?? null : null}, text: async () => text, json: async () => JSON.parse(text) }
}) as typeof fetch
