// Default in-memory secret store for local Bun tests and Web staging.
// Native iOS and Android builds replace this file with secrets-native.ts
// (backed by exact:secrets -> Apple Keychain / Android Keystore).
const store = new Map<string, string>()
let forcedFault: 'read' | 'remove' | null = null

export type KeyRead =
  | { state: 'present'; key: string }
  | { state: 'absent' }
  | { state: 'unavailable' }

export function _setTestSecretFault(fault: 'read' | 'remove' | null): void {
  forcedFault = fault
}

export async function readKeyState(): Promise<KeyRead> {
  if (forcedFault === 'read') return { state: 'unavailable' }
  const v = store.get('choir.key')
  return v ? { state: 'present', key: v } : { state: 'absent' }
}

export async function readKey(): Promise<string> {
  const s = await readKeyState()
  return s.state === 'present' ? s.key : ''
}

export async function readKeyId(): Promise<string> {
  if (forcedFault === 'read') return ''
  return store.get('choir.key-id') ?? ''
}

export async function writeKeyPair(key: string, keyId: string): Promise<void> {
  store.set('choir.key', key)
  store.set('choir.key-id', keyId)
}

export async function removeKeyPair(): Promise<void> {
  if (forcedFault === 'remove') throw new Error('SecretUnavailable')
  store.delete('choir.key')
  store.delete('choir.key-id')
}
