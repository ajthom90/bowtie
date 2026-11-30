import { describe, expect, it } from 'vitest'
import {
  PAUSED_PROMPT_MS,
  PLAYING_PROMPT_MS,
  PROMPT_GRACE_MS,
  idlePromptText,
  idleState,
} from './idleModel'

describe('idleState', () => {
  it('stays active while playing with recent input', () => {
    expect(idleState({ now: PLAYING_PROMPT_MS - 1, lastActivity: 0, pausedSince: null })).toEqual({
      kind: 'active',
    })
  })

  it('asks after four hours of playing without input, then stops', () => {
    const at = PLAYING_PROMPT_MS
    expect(idleState({ now: at, lastActivity: 0, pausedSince: null })).toEqual({
      kind: 'prompt',
      stopAt: at + PROMPT_GRACE_MS,
    })
    expect(idleState({ now: at + PROMPT_GRACE_MS, lastActivity: 0, pausedSince: null })).toEqual({
      kind: 'stop',
    })
  })

  it('asks sooner when paused', () => {
    const paused = 1000
    expect(
      idleState({ now: paused + PAUSED_PROMPT_MS - 1, lastActivity: 0, pausedSince: paused }).kind,
    ).toBe('active')
    expect(idleState({ now: paused + PAUSED_PROMPT_MS, lastActivity: 0, pausedSince: paused }).kind).toBe(
      'prompt',
    )
  })

  it('counts input after the pause', () => {
    const s = idleState({ now: PAUSED_PROMPT_MS + 10, lastActivity: 20, pausedSince: 0 })
    expect(s.kind).toBe('active')
  })

  it('formats the countdown', () => {
    expect(idlePromptText({ kind: 'prompt', stopAt: 45_000 }, 0)).toBe('Stopping in 45 s to free the tuner.')
    expect(idlePromptText({ kind: 'active' }, 0)).toBe('')
  })
})
