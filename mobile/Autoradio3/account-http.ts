// Browser and test transport. Standalone builds bind this port to exact:http.
export const accountHTTP = ((input: string, init?: RequestInit) => fetch(input, init)) as typeof fetch
