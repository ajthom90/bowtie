import { describe, expect, it } from 'vitest'
import type { DeviceSession } from '../api/client'
import {
  MIN_PASSWORD_LENGTH,
  deviceDetail,
  deviceTitle,
  passwordProblem,
  relativeTime,
  sortSessions,
} from './devicesModel'

const now = new Date('2026-11-30T12:00:00Z')

function session(over: Partial<DeviceSession>): DeviceSession {
  return {
    id: 'x',
    name: '',
    client: '',
    ip: '',
    signedInAt: null,
    lastActiveAt: null,
    current: false,
    ...over,
  }
}

describe('deviceTitle', () => {
  it('prefers the name, then the client, then a placeholder', () => {
    expect(deviceTitle(session({ name: 'Den TV', client: 'Roku' }))).toBe('Den TV')
    expect(deviceTitle(session({ name: ' ', client: 'Chrome on Mac' }))).toBe('Chrome on Mac')
    expect(deviceTitle(session({}))).toBe('Unknown device')
  })
})

describe('relativeTime', () => {
  it('reads like speech', () => {
    expect(relativeTime('2026-11-30T11:59:30Z', now)).toBe('just now')
    expect(relativeTime('2026-11-30T11:59:00Z', now)).toBe('1 minute ago')
    expect(relativeTime('2026-11-30T11:15:00Z', now)).toBe('45 minutes ago')
    expect(relativeTime('2026-11-30T11:00:00Z', now)).toBe('1 hour ago')
    expect(relativeTime('2026-11-30T02:00:00Z', now)).toBe('10 hours ago')
    expect(relativeTime('2026-11-29T10:00:00Z', now)).toBe('yesterday')
    expect(relativeTime('2026-11-20T12:00:00Z', now)).toBe('10 days ago')
  })
  it('is empty for unknown times and clamps the future', () => {
    expect(relativeTime(null, now)).toBe('')
    expect(relativeTime('nonsense', now)).toBe('')
    expect(relativeTime('2026-11-30T12:05:00Z', now)).toBe('just now')
  })
})

describe('deviceDetail', () => {
  it('lists client, address and activity', () => {
    const s = session({
      name: 'Den TV',
      client: 'Roku',
      ip: '192.168.1.40',
      lastActiveAt: '2026-11-30T11:55:00Z',
      signedInAt: '2026-11-20T12:00:00Z',
    })
    expect(deviceDetail(s, now)).toBe('Roku · 192.168.1.40 · Active 5 minutes ago · Signed in 10 days ago')
  })
  it('does not repeat a client that is already the title, nor this browser\'s activity', () => {
    const s = session({
      name: 'Chrome on Mac',
      client: 'Chrome on Mac',
      ip: '10.0.0.2',
      current: true,
      lastActiveAt: '2026-11-30T11:59:00Z',
    })
    expect(deviceDetail(s, now)).toBe('10.0.0.2')
  })
})

describe('sortSessions', () => {
  it('puts this browser first, then most recently active', () => {
    const list = [
      session({ id: 'old', lastActiveAt: '2026-11-01T00:00:00Z' }),
      session({ id: 'unknown' }),
      session({ id: 'me', current: true, lastActiveAt: '2026-10-01T00:00:00Z' }),
      session({ id: 'new', lastActiveAt: '2026-11-30T00:00:00Z' }),
    ]
    expect(sortSessions(list).map((s) => s.id)).toEqual(['me', 'new', 'old', 'unknown'])
    expect(list[0].id).toBe('old') // input untouched
  })
})

describe('passwordProblem', () => {
  it('asks for the current password', () => {
    expect(passwordProblem('', 'long-enough', 'long-enough')).toMatch(/current password/)
  })
  it('needs a long enough new password', () => {
    expect(MIN_PASSWORD_LENGTH).toBe(8)
    expect(passwordProblem('old', 'short', 'short')).toMatch(/at least 8/)
  })
  it('rejects the same password and a mismatch', () => {
    expect(passwordProblem('same-pass', 'same-pass', 'same-pass')).toMatch(/same as the current/)
    expect(passwordProblem('old', 'new-password', 'new-passwrod')).toMatch(/don't match/)
  })
  it('accepts a good change', () => {
    expect(passwordProblem('old', 'new-password', 'new-password')).toBeNull()
  })
})
