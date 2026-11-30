import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { PAUSED_PROMPT_MS, PROMPT_GRACE_MS } from './idleModel'
import { useIdleWatch } from './useIdleWatch'

;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

let host: HTMLDivElement
let root: Root
let keep: () => void = () => {}

beforeEach(() => {
  vi.useFakeTimers()
  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
})

afterEach(() => {
  act(() => root.unmount())
  host.remove()
  vi.useRealTimers()
})

function Probe({ paused, onStop }: { paused: boolean; onStop: () => void }) {
  const idle = useIdleWatch({ enabled: true, paused, onStop })
  keep = idle.keepWatching
  return <span>{idle.state.kind}</span>
}

const text = () => host.textContent ?? ''

describe('useIdleWatch', () => {
  it('asks after a long pause and stops once if unanswered', () => {
    const onStop = vi.fn()
    act(() => root.render(<Probe paused onStop={onStop} />))
    act(() => vi.advanceTimersByTime(PAUSED_PROMPT_MS + 1000))
    expect(text()).toBe('prompt')
    // A stray mouse move doesn't dismiss the prompt.
    act(() => {
      document.dispatchEvent(new Event('pointermove'))
    })
    act(() => vi.advanceTimersByTime(PROMPT_GRACE_MS + 2000))
    expect(text()).toBe('stop')
    expect(onStop).toHaveBeenCalledTimes(1)
  })

  it('Keep watching starts the clock over', () => {
    const onStop = vi.fn()
    act(() => root.render(<Probe paused onStop={onStop} />))
    act(() => vi.advanceTimersByTime(PAUSED_PROMPT_MS + 1000))
    expect(text()).toBe('prompt')
    act(() => keep())
    expect(text()).toBe('active')
    act(() => vi.advanceTimersByTime(PAUSED_PROMPT_MS - 5000))
    expect(text()).toBe('active')
    expect(onStop).not.toHaveBeenCalled()
  })

  it('input before the prompt counts as activity', () => {
    const onStop = vi.fn()
    act(() => root.render(<Probe paused onStop={onStop} />))
    act(() => vi.advanceTimersByTime(PAUSED_PROMPT_MS - 5000))
    act(() => {
      document.dispatchEvent(new Event('keydown'))
    })
    act(() => vi.advanceTimersByTime(10_000))
    expect(text()).toBe('active')
  })
})
