// Test and non-device host. Device staging binds this port to exact:http.
export const accountHTTP = ((input, init) => fetch(input, init)) as typeof fetch
