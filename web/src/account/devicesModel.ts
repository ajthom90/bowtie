import type { DeviceSession } from '../api/client'

/** Shortest new password the Account form accepts. */
export const MIN_PASSWORD_LENGTH = 8

/** The device's name in the list. */
export function deviceTitle(s: DeviceSession): string {
  return s.name.trim() || s.client.trim() || 'Unknown device'
}

/** "3 minutes ago"; "" when the time is unknown or unreadable. */
export function relativeTime(iso: string | null, now: Date): string {
  if (!iso) return ''
  const t = Date.parse(iso)
  if (Number.isNaN(t)) return ''
  const sec = Math.max(0, Math.round((now.getTime() - t) / 1000))
  if (sec < 60) return 'just now'
  const min = Math.floor(sec / 60)
  if (min < 60) return min === 1 ? '1 minute ago' : `${min} minutes ago`
  const hr = Math.floor(min / 60)
  if (hr < 24) return hr === 1 ? '1 hour ago' : `${hr} hours ago`
  const day = Math.floor(hr / 24)
  if (day === 1) return 'yesterday'
  return `${day} days ago`
}

/** The line under a device's name: client (if not already the name), address, activity, start. */
export function deviceDetail(s: DeviceSession, now: Date): string {
  const parts: string[] = []
  const client = s.client.trim()
  if (client && client !== deviceTitle(s)) parts.push(client)
  if (s.ip) parts.push(s.ip)
  // This browser is marked with a badge; its own activity is always "now".
  if (!s.current) {
    const active = relativeTime(s.lastActiveAt, now)
    if (active) parts.push(`Active ${active}`)
  }
  const since = relativeTime(s.signedInAt, now)
  if (since) parts.push(`Signed in ${since}`)
  return parts.join(' · ')
}

/** This browser first, then most recently active. */
export function sortSessions(list: DeviceSession[]): DeviceSession[] {
  const time = (iso: string | null) => {
    const t = iso ? Date.parse(iso) : NaN
    return Number.isNaN(t) ? 0 : t
  }
  return [...list].sort((a, b) => {
    if (a.current !== b.current) return a.current ? -1 : 1
    return time(b.lastActiveAt) - time(a.lastActiveAt)
  })
}

/** Why the change-password form can't be sent yet, or null when it can. */
export function passwordProblem(current: string, next: string, confirm: string): string | null {
  if (!current) return 'Enter your current password.'
  if ([...next].length < MIN_PASSWORD_LENGTH) {
    return `Use at least ${MIN_PASSWORD_LENGTH} characters for the new password.`
  }
  if (next === current) return 'The new password is the same as the current one.'
  if (next !== confirm) return "The new passwords don't match."
  return null
}

export const DEVICES_COPY = {
  lead: 'Phones, computers and TVs signed in to your account. Sign out any you don’t recognise.',
  revokeConfirm: (name: string) => `Sign out ${name}? It will need your password or a new TV code to sign in again.`,
  othersConfirm: 'Sign out every other device? This browser stays signed in.',
  everywhereConfirm: 'Sign out everywhere, including this browser?',
  thisBrowserConfirm: 'Sign out of this browser?',
  othersDone: 'Every other device is signed out.',
  revokeDone: (name: string) => `${name} is signed out.`,
  passwordLead:
    'Changing your password signs out every other device, including TVs. This browser stays signed in.',
  passwordDone: 'Password changed. Your other devices are signed out.',
  wrongCurrent: 'Your current password isn’t right.',
} as const
