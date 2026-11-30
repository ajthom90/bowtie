import { useCallback, useEffect, useRef, useState } from 'react'
import { type Recording, type RecordingRule } from '../api/client'
import { viewerErrorText } from '../api/errorText'
import { useAuth } from '../auth/AuthContext'
import { lockText } from '../guide/searchModel'
import {
  EMPTY_TAB_COPY,
  RECORDINGS_TABS,
  failureLine,
  formatClock,
  formatDuration,
  formatSize,
  formatWhen,
  isListTab,
  isSeriesRecording,
  recordingBadges,
  removeConfirmText,
  rowActions,
  tabQuery,
  type RecordingListTab,
  type RecordingsTab,
} from './recordingsModel'
import { EditRuleDialog } from './EditRuleDialog'
import { ruleSummary, stopShowConfirmText } from './seriesModel'
import { ContinueWatching } from './ContinueWatching'
import { ManualRecordDialog } from './ManualRecordDialog'
import { selectContinueWatching, withPositionReset } from './continueModel'
import { prepareDownload, preparingLabel, saveFile } from './downloadModel'
import styles from './Recordings.module.css'

/** Refresh while open so states (recording → converting → ready) move on their own. */
const REFRESH_MS = 20_000

type Props = {
  tab: RecordingsTab
  onTab: (tab: RecordingsTab) => void
  onGuide: () => void
  onMultiview?: () => void
  onAdmin?: () => void
  onAccount?: () => void
  onPlay: (rec: Recording) => void
  /** Plays from the saved position without asking (Continue watching). */
  onResume?: (rec: Recording) => void
}

export function Recordings({
  tab,
  onTab,
  onGuide,
  onMultiview,
  onAdmin,
  onAccount,
  onPlay,
  onResume,
}: Props) {
  const { user, logout } = useAuth()

  return (
    <div className={styles.page}>
      <header className={styles.toolbar}>
        <div className={styles.toolbarLeft}>
          <span className={styles.brand}>Bowtie</span>
          <span className={styles.subtitle}>Recordings</span>
        </div>
        <div className={styles.toolbarRight}>
          <button type="button" className={styles.btn} onClick={onGuide}>
            Guide
          </button>
          {onMultiview ? (
            <button type="button" className={styles.btn} onClick={onMultiview}>
              Multiview
            </button>
          ) : null}
          {onAdmin ? (
            <button type="button" className={styles.btn} onClick={onAdmin}>
              Admin
            </button>
          ) : null}
          {onAccount ? (
            <button type="button" className={styles.btn} onClick={onAccount} title="Account">
              {user?.username}
            </button>
          ) : (
            <span className={styles.subtitle}>{user?.username}</span>
          )}
          <button type="button" className={styles.btn} onClick={() => void logout()}>
            Sign out
          </button>
        </div>
      </header>

      <nav className={styles.nav} aria-label="Recordings">
        {RECORDINGS_TABS.map((t) => (
          <button
            key={t.id}
            type="button"
            className={`${styles.navBtn}${tab === t.id ? ` ${styles.navBtnActive}` : ''}`}
            aria-current={tab === t.id ? 'page' : undefined}
            onClick={() => onTab(t.id)}
          >
            {t.label}
          </button>
        ))}
      </nav>

      <main className={styles.body}>
        {isListTab(tab) ? (
          <RecordingList key={tab} tab={tab} onPlay={onPlay} onResume={onResume ?? onPlay} />
        ) : (
          <ShowsList />
        )}
      </main>
    </div>
  )
}

/** Upcoming / Recorded / Missed. */
function RecordingList({
  tab,
  onPlay,
  onResume,
}: {
  tab: RecordingListTab
  onPlay: (rec: Recording) => void
  onResume: (rec: Recording) => void
}) {
  const { client } = useAuth()
  const [rows, setRows] = useState<Recording[] | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)
  const [busyId, setBusyId] = useState<number | null>(null)
  const [manualOpen, setManualOpen] = useState(false)
  const [notice, setNotice] = useState<string | null>(null)
  // Bumped by every load and every local change: a list that was already on
  // its way (say the 20 s refresh) can't undo a change made since it left.
  const generation = useRef(0)

  const load = useCallback(
    async (opts?: { quiet?: boolean }) => {
      const mine = ++generation.current
      if (!opts?.quiet) {
        setLoading(true)
        setError(null)
      }
      try {
        const data = await client.listRecordings(tabQuery(tab))
        if (mine !== generation.current) return
        setRows(data)
        setError(null)
      } catch (err) {
        if (!opts?.quiet) {
          setRows(null)
          setError(viewerErrorText(err, 'Failed to load recordings'))
        }
      } finally {
        if (!opts?.quiet) setLoading(false)
      }
    },
    [client, tab],
  )

  useEffect(() => {
    setRows(null)
    setActionError(null)
    void load()
  }, [load])

  useEffect(() => {
    const id = window.setInterval(() => {
      if (document.visibilityState === 'visible') void load({ quiet: true })
    }, REFRESH_MS)
    return () => window.clearInterval(id)
  }, [load])

  const act = async (rec: Recording, fn: () => Promise<void>, fallback: string) => {
    setBusyId(rec.id)
    setActionError(null)
    try {
      await fn()
    } catch (err) {
      setActionError(viewerErrorText(err, fallback))
    } finally {
      setBusyId(null)
    }
  }

  const onStop = (rec: Recording) => {
    if (!window.confirm(`Stop recording “${rec.title}” now? What's recorded so far is kept.`)) return
    void act(
      rec,
      async () => {
        await client.stopRecording(rec.id)
        await load({ quiet: true })
      },
      'Could not stop the recording.',
    )
  }

  const onRemove = (rec: Recording, kind: 'cancel' | 'delete') => {
    if (!window.confirm(removeConfirmText(rec, kind))) return
    void act(
      rec,
      async () => {
        await client.deleteRecording(rec.id)
        generation.current++
        setRows((rs) => rs?.filter((r) => r.id !== rec.id) ?? rs)
      },
      kind === 'cancel' ? 'Could not cancel the recording.' : 'Could not delete the recording.',
    )
  }

  const onKeep = (rec: Recording) => {
    void act(
      rec,
      async () => {
        const updated = await client.patchRecording(rec.id, { protected: !rec.protected })
        generation.current++
        setRows((rs) => rs?.map((r) => (r.id === rec.id ? { ...r, ...updated } : r)) ?? rs)
      },
      'Could not update the recording.',
    )
  }

  /** Remove from Continue watching: reset the position so it drops out everywhere. */
  const onForget = (rec: Recording) => {
    void act(
      rec,
      async () => {
        await client.setRecordingPosition(rec.id, 0)
        generation.current++
        setRows((rs) => rs?.map((r) => (r.id === rec.id ? withPositionReset(r) : r)) ?? rs)
      },
      'Could not remove it from Continue watching.',
    )
  }

  const now = new Date()
  const continueItems = tab === 'recorded' && rows ? selectContinueWatching(rows) : []

  const onManualDone = (warning?: string) => {
    setManualOpen(false)
    setNotice(warning ?? null)
    void load({ quiet: true })
  }

  return (
    <>
      {tab === 'upcoming' ? (
        <div className={styles.listTools}>
          <button type="button" className={styles.btn} onClick={() => setManualOpen(true)}>
            Record by time
          </button>
        </div>
      ) : null}
      {manualOpen ? (
        <ManualRecordDialog onClose={() => setManualOpen(false)} onDone={onManualDone} />
      ) : null}
      {notice ? (
        <p className={styles.status} role="status">
          {notice}
        </p>
      ) : null}
      {actionError ? (
        <p className={styles.statusError} role="alert">
          {actionError}
        </p>
      ) : null}
      <ContinueWatching
        items={continueItems}
        onPlay={onResume}
        onRemove={onForget}
        busyId={busyId}
      />

      {loading && rows === null ? <p className={styles.status}>Loading…</p> : null}

      {error ? (
        <div className={styles.status}>
          <p className={styles.statusError}>{error}</p>
          <button type="button" className={styles.btn} onClick={() => void load()}>
            Try again
          </button>
        </div>
      ) : null}

      {rows && rows.length === 0 ? <p className={styles.status}>{EMPTY_TAB_COPY[tab]}</p> : null}

      {rows && rows.length > 0 && continueItems.length > 0 ? (
        <h2 className={styles.listHeading}>All recordings</h2>
      ) : null}

      {rows && rows.length > 0 ? (
        <ul className={styles.list}>
          {rows.map((rec) => (
            <RecordingRow
              key={rec.id}
              rec={rec}
              tab={tab}
              now={now}
              busy={busyId === rec.id}
              onPlay={() => onPlay(rec)}
              onStop={() => onStop(rec)}
              onRemove={(kind) => onRemove(rec, kind)}
              onKeep={() => onKeep(rec)}
            />
          ))}
        </ul>
      ) : null}
    </>
  )
}

/** Series rules: every show being recorded. */
function ShowsList() {
  const { client } = useAuth()
  const [editing, setEditing] = useState<RecordingRule | null>(null)
  const [rules, setRules] = useState<RecordingRule[] | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)
  const [busyId, setBusyId] = useState<number | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    setError(null)
    try {
      setRules(await client.listRecordingRules())
    } catch (err) {
      setRules(null)
      setError(viewerErrorText(err, 'Failed to load shows'))
    } finally {
      setLoading(false)
    }
  }, [client])

  useEffect(() => {
    void load()
  }, [load])

  const onStopShow = async (rule: RecordingRule) => {
    if (!window.confirm(stopShowConfirmText(rule))) return
    setBusyId(rule.id)
    setActionError(null)
    try {
      await client.deleteRecordingRule(rule.id)
      setRules((rs) => rs?.filter((r) => r.id !== rule.id) ?? rs)
    } catch (err) {
      setActionError(viewerErrorText(err, 'Could not stop recording this show.'))
    } finally {
      setBusyId(null)
    }
  }

  return (
    <>
      {editing ? (
        <EditRuleDialog
          rule={editing}
          onClose={() => setEditing(null)}
          onSaved={async () => {
            await load()
            setEditing(null)
          }}
        />
      ) : null}
      {actionError ? (
        <p className={styles.statusError} role="alert">
          {actionError}
        </p>
      ) : null}
      {loading && rules === null ? <p className={styles.status}>Loading…</p> : null}
      {error ? (
        <div className={styles.status}>
          <p className={styles.statusError}>{error}</p>
          <button type="button" className={styles.btn} onClick={() => void load()}>
            Try again
          </button>
        </div>
      ) : null}
      {rules && rules.length === 0 ? <p className={styles.status}>{EMPTY_TAB_COPY.shows}</p> : null}
      {rules && rules.length > 0 ? (
        <ul className={styles.list}>
          {rules.map((rule) => (
            <li key={rule.id} className={styles.row}>
              <div className={styles.rowMain}>
                <div className={styles.rowTitleLine}>
                  <span className={styles.rowTitle}>{rule.title}</span>
                </div>
                <div className={styles.rowMeta}>{ruleSummary(rule)}</div>
                <div className={styles.rowBy}>
                  {rule.scheduledBy ? `Added by ${rule.scheduledBy}` : 'Added by a removed user'}
                </div>
              </div>
              {rule.canManage ? (
                <div className={styles.rowActions}>
                  {rule.editable === true ? (
                    <button
                      type="button"
                      className={styles.btn}
                      disabled={busyId === rule.id}
                      onClick={() => setEditing(rule)}
                    >
                      Edit
                    </button>
                  ) : null}
                  <button
                    type="button"
                    className={`${styles.btn} ${styles.btnDanger}`}
                    disabled={busyId === rule.id}
                    onClick={() => void onStopShow(rule)}
                  >
                    Stop recording this show
                  </button>
                </div>
              ) : null}
            </li>
          ))}
        </ul>
      ) : null}
    </>
  )
}

function RecordingRow({
  rec,
  tab,
  now,
  busy,
  onPlay,
  onStop,
  onRemove,
  onKeep,
}: {
  rec: Recording
  tab: RecordingListTab
  now: Date
  busy: boolean
  onPlay: () => void
  onStop: () => void
  onRemove: (kind: 'cancel' | 'delete') => void
  onKeep: () => void
}) {
  const badges = recordingBadges(rec)
  const actions = rowActions(rec)
  const remove = actions.remove
  const failure = failureLine(rec)
  const meta = [rec.channelName, formatWhen(rec.start, rec.stop, now)]
  if (tab === 'recorded') {
    meta.push(formatDuration(rec.durationSec), formatSize(rec.sizeBytes))
  }

  return (
    <li className={styles.row}>
      <div className={styles.rowMain}>
        <div className={styles.rowTitleLine}>
          <span className={styles.rowTitle}>{rec.title}</span>
          {badges.map((b) => (
            <span
              key={b.label}
              className={`${styles.badge} ${b.tone === 'live' ? styles.badgeLive : ''} ${b.tone === 'warn' ? styles.badgeWarn : ''}`}
            >
              {b.label}
            </span>
          ))}
          {isSeriesRecording(rec) ? <span className={styles.badge}>Series</span> : null}
          {rec.locked ? (
            <span className={`${styles.badge} ${styles.badgeLock}`}>{lockText(rec.rating)}</span>
          ) : null}
          {rec.protected && !actions.keep ? <span className={styles.badge}>Kept</span> : null}
        </div>
        {rec.subtitle ? <div className={styles.rowSub}>{rec.subtitle}</div> : null}
        <div className={styles.rowMeta}>{meta.join(' · ')}</div>
        {failure ? (
          <div className={rec.failure === 'skipped' ? styles.skipped : styles.failure}>{failure}</div>
        ) : null}
        <div className={styles.rowBy}>
          {rec.scheduledBy ? `Scheduled by ${rec.scheduledBy}` : 'Scheduled by a removed user'}
          {actions.play && rec.positionSec > 10 ? ` · Watched to ${formatClock(rec.positionSec)}` : ''}
        </div>
      </div>
      <div className={styles.rowActions}>
        {actions.play ? (
          <button
            type="button"
            className={`${styles.btn} ${styles.btnPrimary}`}
            onClick={onPlay}
            disabled={actions.playLocked}
            title={actions.playLocked ? 'Blocked by parental controls' : undefined}
          >
            Play
          </button>
        ) : null}
        {actions.play && !actions.playLocked ? <DownloadButton rec={rec} /> : null}
        {actions.stop ? (
          <button type="button" className={styles.btn} disabled={busy} onClick={onStop}>
            Stop
          </button>
        ) : null}
        {actions.keep ? (
          <button
            type="button"
            className={styles.btn}
            disabled={busy}
            onClick={onKeep}
            aria-pressed={rec.protected}
            title="Kept recordings are never deleted automatically when space runs low"
          >
            {rec.protected ? 'Kept ✓' : 'Keep'}
          </button>
        ) : null}
        {remove ? (
          <button
            type="button"
            className={`${styles.btn} ${styles.btnDanger}`}
            disabled={busy}
            onClick={() => onRemove(remove)}
          >
            {remove === 'cancel' ? 'Cancel' : 'Delete'}
          </button>
        ) : null}
      </div>
    </li>
  )
}

/**
 * Saves a ready recording as an MP4: the server prepares the file (a minute
 * at most for long recordings), then the browser downloads it.
 */
function DownloadButton({ rec }: { rec: Recording }) {
  const { client } = useAuth()
  const [progress, setProgress] = useState<number | null>(null)
  const [error, setError] = useState<string | null>(null)
  const abort = useRef<AbortController | null>(null)

  useEffect(() => () => abort.current?.abort(), [])

  const start = async () => {
    abort.current?.abort()
    const ctl = new AbortController()
    abort.current = ctl
    setError(null)
    setProgress(0)
    try {
      const ready = await prepareDownload(() => client.prepareRecordingDownload(rec.id), setProgress, ctl.signal)
      saveFile(ready.url, ready.fileName)
    } catch (err) {
      if (ctl.signal.aborted) return
      setError(viewerErrorText(err, "Couldn't prepare the download. Try again."))
    } finally {
      if (!ctl.signal.aborted) setProgress(null)
    }
  }

  return (
    <>
      <button
        type="button"
        className={styles.btn}
        disabled={progress !== null}
        onClick={() => void start()}
        title="Save this recording as an MP4 to watch without a connection"
      >
        {progress !== null ? preparingLabel(progress) : 'Download'}
      </button>
      {error ? (
        <span className={styles.failure} role="alert">
          {error}
        </span>
      ) : null}
    </>
  )
}
