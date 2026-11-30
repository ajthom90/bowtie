import { useCallback, useEffect, useRef, useState } from 'react'
import { idleState, type IdleState } from './idleModel'

const ACTIVITY_EVENTS = ['pointerdown', 'pointermove', 'keydown', 'wheel', 'touchstart'] as const
const TICK_MS = 1000

/**
 * "Still watching?" clock for a live player. `enabled` is false while no
 * session is open (starting, error, stopped). `paused` is the player's pause
 * state. Calls `onStop` once when the prompt goes unanswered.
 */
export function useIdleWatch(opts: { enabled: boolean; paused: boolean; onStop: () => void }) {
  const { enabled, paused, onStop } = opts
  const lastActivity = useRef(Date.now())
  const pausedSince = useRef<number | null>(null)
  const onStopRef = useRef(onStop)
  onStopRef.current = onStop
  const [state, setStateRaw] = useState<IdleState>({ kind: 'active' })
  const stateRef = useRef<IdleState>(state)
  const setState = useCallback((s: IdleState) => {
    const prev = stateRef.current
    if (prev.kind === s.kind && (s.kind !== 'prompt' || (prev.kind === 'prompt' && prev.stopAt === s.stopAt))) return
    stateRef.current = s
    setStateRaw(s)
  }, [])
  const [now, setNow] = useState(() => Date.now())

  useEffect(() => {
    pausedSince.current = paused ? Date.now() : null
  }, [paused])

  const keepWatching = useCallback(() => {
    lastActivity.current = Date.now()
    setState({ kind: 'active' })
  }, [setState])

  useEffect(() => {
    // Any input counts while no prompt is up; once it is, only an answer does,
    // so a stray mouse nudge can't hide it before it is read.
    const onInput = () => {
      if (stateRef.current.kind === 'active') lastActivity.current = Date.now()
    }
    for (const e of ACTIVITY_EVENTS) document.addEventListener(e, onInput, { passive: true })
    return () => {
      for (const e of ACTIVITY_EVENTS) document.removeEventListener(e, onInput)
    }
  }, [])

  useEffect(() => {
    if (!enabled) {
      setState({ kind: 'active' })
      return
    }
    // The clock is not reset here: an automatic restart is not someone
    // watching. Starting or resuming playback takes input, which counts.
    const tick = () => {
      const t = Date.now()
      const s = idleState({ now: t, lastActivity: lastActivity.current, pausedSince: pausedSince.current })
      setNow(t)
      const wasStopped = stateRef.current.kind === 'stop'
      setState(s)
      if (s.kind === 'stop' && !wasStopped) onStopRef.current()
    }
    const id = window.setInterval(tick, TICK_MS)
    return () => window.clearInterval(id)
  }, [enabled, setState])

  return { state: enabled ? state : ({ kind: 'active' } as IdleState), now, keepWatching }
}
