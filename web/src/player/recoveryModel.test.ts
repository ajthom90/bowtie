import { describe, expect, it } from 'vitest'
import { createRecoveryPolicy, MAX_RESTARTS, RECOVERY_RESET_MS } from './recoveryModel'

describe('createRecoveryPolicy', () => {
  it('reloads once on a network error, then restarts, then gives up', () => {
    const p = createRecoveryPolicy()
    expect(p.next('network', 0)).toBe('reload')
    expect(p.next('network', 1000)).toBe('restart')
    p.sessionStarted()
    // A fresh session may reload in place again.
    expect(p.next('network', 2000)).toBe('reload')
    expect(p.next('network', 3000)).toBe('restart')
    p.sessionStarted()
    expect(p.next('network', 4000)).toBe('reload')
    expect(p.next('network', 5000)).toBe('giveUp')
  })

  it('recovers a media error in place once', () => {
    const p = createRecoveryPolicy()
    expect(p.next('media', 0)).toBe('recoverMedia')
    expect(p.next('media', 10)).toBe('restart')
  })

  it('restarts straight away for other errors', () => {
    const p = createRecoveryPolicy()
    for (let i = 0; i < MAX_RESTARTS; i++) expect(p.next('other', i)).toBe('restart')
    expect(p.next('other', 99)).toBe('giveUp')
  })

  it('without in-place recovery (native HLS) goes straight to restarts', () => {
    const p = createRecoveryPolicy({ inPlace: false })
    expect(p.next('network', 0)).toBe('restart')
    expect(p.next('media', 1)).toBe('restart')
    expect(p.next('media', 2)).toBe('giveUp')
  })

  it('refills the budget after a minute of healthy playback', () => {
    const p = createRecoveryPolicy()
    expect(p.next('other', 0)).toBe('restart')
    p.healthy(10_000)
    p.healthy(20_000) // later calls don't move the start
    expect(p.next('other', 10_000 + RECOVERY_RESET_MS)).toBe('restart')
    p.healthy(100_000)
    expect(p.next('other', 100_000 + RECOVERY_RESET_MS)).toBe('restart')
  })

  it('a channel that never plays gives up however slow each attempt is', () => {
    const p = createRecoveryPolicy()
    expect(p.next('other', 0)).toBe('restart')
    expect(p.next('other', 5 * RECOVERY_RESET_MS)).toBe('restart')
    expect(p.next('other', 10 * RECOVERY_RESET_MS)).toBe('giveUp')
  })

  it('playing for less than a minute does not refill', () => {
    const p = createRecoveryPolicy()
    p.next('other', 0)
    p.healthy(1000)
    p.next('other', 30_000)
    p.healthy(31_000)
    expect(p.next('other', 31_000 + RECOVERY_RESET_MS - 1)).toBe('giveUp')
  })

  it('reset starts over', () => {
    const p = createRecoveryPolicy()
    p.next('network', 0)
    p.next('network', 1)
    p.next('network', 2)
    p.reset()
    expect(p.next('network', 3)).toBe('reload')
  })
})
