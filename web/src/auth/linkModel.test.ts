import { describe, expect, it } from 'vitest'
import {
  CODE_LENGTH,
  codeFromSearch,
  deviceLabel,
  formatCodeInput,
  isCompleteCode,
  isLinkPath,
  normalizeCode,
  APPROVE_WARNING,
  differentNetworkWarning,
  requestAgeText,
  requestFacts,
} from './linkModel'

describe('normalizeCode', () => {
  it('uppercases and strips everything but letters and digits', () => {
    expect(normalizeCode('bcdf-2345')).toBe('BCDF2345')
    expect(normalizeCode(' BC DF–23 45 ')).toBe('BCDF2345')
  })
  it('caps at eight characters', () => {
    expect(CODE_LENGTH).toBe(8)
    expect(normalizeCode('BCDF2345XYZ')).toBe('BCDF2345')
  })
})

describe('formatCodeInput', () => {
  it('inserts the dash after four characters', () => {
    expect(formatCodeInput('bcd')).toBe('BCD')
    expect(formatCodeInput('bcdf')).toBe('BCDF')
    expect(formatCodeInput('bcdf2')).toBe('BCDF-2')
    expect(formatCodeInput('BCDF2345')).toBe('BCDF-2345')
    expect(formatCodeInput('bcdf-2345-99')).toBe('BCDF-2345')
  })
})

describe('isCompleteCode', () => {
  it('needs eight letters or digits', () => {
    expect(isCompleteCode('BCDF-2345')).toBe(true)
    expect(isCompleteCode('bcdf2345')).toBe(true)
    expect(isCompleteCode('BCDF-234')).toBe(false)
    expect(isCompleteCode('')).toBe(false)
  })
})

describe('codeFromSearch', () => {
  it('reads ?code= and normalizes it', () => {
    expect(codeFromSearch('?code=BCDF2345')).toBe('BCDF2345')
    expect(codeFromSearch('?code=bcdf-2345&x=1')).toBe('BCDF2345')
  })
  it('is empty when absent', () => {
    expect(codeFromSearch('')).toBe('')
    expect(codeFromSearch('?other=1')).toBe('')
  })
})

describe('isLinkPath', () => {
  it('matches /link with or without a trailing slash', () => {
    expect(isLinkPath('/link')).toBe(true)
    expect(isLinkPath('/link/')).toBe(true)
    expect(isLinkPath('/')).toBe(false)
    expect(isLinkPath('/linked')).toBe(false)
  })
})

describe('deviceLabel', () => {
  it('uses the device name or a fallback', () => {
    expect(deviceLabel('Living room Apple TV')).toBe('Living room Apple TV')
    expect(deviceLabel('  ')).toBe('a TV')
  })
})

describe('requestAgeText', () => {
  it('reads like speech', () => {
    expect(requestAgeText(undefined)).toBe('')
    expect(requestAgeText(3)).toBe('just now')
    expect(requestAgeText(40)).toBe('40 seconds ago')
    expect(requestAgeText(61)).toBe('1 minute ago')
    expect(requestAgeText(185)).toBe('3 minutes ago')
  })
})

describe('requestFacts', () => {
  it('names the address and age when known', () => {
    expect(requestFacts({ requestIp: '203.0.113.9', ageSeconds: 130 })).toBe('Asked from 203.0.113.9, 2 minutes ago.')
    expect(requestFacts({ requestIp: '203.0.113.9' })).toBe('Asked from 203.0.113.9.')
    expect(requestFacts({ ageSeconds: 5 })).toBe('Asked just now.')
    expect(requestFacts({})).toBe('')
  })
})

describe('approval warnings', () => {
  it('always warns against codes from someone else', () => {
    expect(APPROVE_WARNING).toMatch(/Never approve a code someone sent you/)
  })
  it('adds a network warning only when the addresses differ', () => {
    expect(differentNetworkWarning({ sameIp: false })).toMatch(/different network/)
    expect(differentNetworkWarning({ sameIp: true })).toBeNull()
    expect(differentNetworkWarning({})).toBeNull()
  })
})
