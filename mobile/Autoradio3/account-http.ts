// Browser and test transport. Standalone builds bind this port to exact:http.
export const accountHTTP = ((input: string, init?: RequestInit) => fetch(input, init)) as typeof fetch

export const publicDirectory = (url: string) => fetch(url,{ credentials:'omit',referrerPolicy:'no-referrer' })
