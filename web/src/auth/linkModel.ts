/** Quick sign-in codes: eight letters/digits, shown as XXXX-XXXX. */
export const CODE_LENGTH = 8

/** Uppercase letters and digits only, at most eight (the server normalizes the same way). */
export function normalizeCode(raw: string): string {
  return raw
    .toUpperCase()
    .replace(/[^A-Z0-9]/g, '')
    .slice(0, CODE_LENGTH)
}

/** What the code box shows while typing: "BCDF-2345". */
export function formatCodeInput(raw: string): string {
  const c = normalizeCode(raw)
  return c.length > 4 ? `${c.slice(0, 4)}-${c.slice(4)}` : c
}

export function isCompleteCode(raw: string): boolean {
  return normalizeCode(raw).length === CODE_LENGTH
}

/** The ?code= of the /link URL a TV shows as a QR code. */
export function codeFromSearch(search: string): string {
  return normalizeCode(new URLSearchParams(search).get('code') ?? '')
}

export function isLinkPath(pathname: string): boolean {
  return pathname === '/link' || pathname === '/link/'
}

/** The device's name, or "a TV" when it didn't send one. */
export function deviceLabel(name: string): string {
  return name.trim() || 'a TV'
}

/** How long ago the TV asked: "just now", "40 seconds ago", "3 minutes ago". */
export function requestAgeText(ageSeconds: number | undefined): string {
  if (ageSeconds === undefined || !Number.isFinite(ageSeconds)) return ''
  const s = Math.max(0, Math.round(ageSeconds))
  if (s < 10) return 'just now'
  if (s < 60) return `${s} seconds ago`
  const m = Math.floor(s / 60)
  return m === 1 ? '1 minute ago' : `${m} minutes ago`
}

/** "Asked from 203.0.113.9, 2 minutes ago." — facts the TV can't fake. */
export function requestFacts(lookup: { requestIp?: string; ageSeconds?: number }): string {
  const ip = lookup.requestIp?.trim()
  const age = requestAgeText(lookup.ageSeconds)
  if (ip && age) return `Asked from ${ip}, ${age}.`
  if (ip) return `Asked from ${ip}.`
  if (age) return `Asked ${age}.`
  return ''
}

/** Always shown on the approve screen: the device's name is its own claim. */
export const APPROVE_WARNING =
  'Only approve a code that is on a TV in front of you right now. Never approve a code someone sent you; it would give them your account.'

/** Extra caution when the TV asked from another address than this browser. */
export function differentNetworkWarning(lookup: { sameIp?: boolean }): string | null {
  return lookup.sameIp === false
    ? 'This request came from a different network than this browser. That can be normal on mobile data, but if you didn’t just start signing in on your own TV, cancel.'
    : null
}
