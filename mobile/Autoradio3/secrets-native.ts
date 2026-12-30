// Native kept-secret store backed by Apple Keychain / Android Keystore.
// Every exact:secrets call uses a literal declared secret.keep name (LLP 1172.009.000 D2).
import { read, write, remove } from 'exact:secrets'

export type KeyRead =
  | { state: 'present'; key: string }
  | { state: 'absent' }
  | { state: 'unavailable' }

export async function readKeyState(): Promise<KeyRead> {
  try {
    const v = await read('choir.key')
    return v ? { state: 'present', key: v } : { state: 'absent' }
  } catch {
    return { state: 'unavailable' }
  }
}

export async function readKey(): Promise<string> {
  const s = await readKeyState()
  return s.state === 'present' ? s.key : ''
}

export async function readKeyId(): Promise<string> {
  try {
    return (await read('choir.key-id')) ?? ''
  } catch {
    return ''
  }
}

export async function writeKeyPair(key: string, keyId: string): Promise<void> {
  try {
    await write('choir.key', key)
    await write('choir.key-id', keyId)
  } catch (e) {
    try { await remove('choir.key') } catch { /* best-effort rollback */ }
    try { await remove('choir.key-id') } catch { /* best-effort rollback */ }
    throw e
  }
}

export async function removeKeyPair(): Promise<void> {
  await remove('choir.key')
  await remove('choir.key-id')
}
