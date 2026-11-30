import { useCallback, useEffect, useState } from 'react'
import { ApiError, type DeviceSession } from '../api/client'
import { viewerErrorText } from '../api/errorText'
import { useAuth } from '../auth/AuthContext'
import { DEVICES_COPY, deviceDetail, deviceTitle, sortSessions } from './devicesModel'
import styles from './Account.module.css'

/** Account → Signed-in devices: list, sign one out, sign out others or everywhere. */
export function Devices() {
  const { client, logout, adoptTokens } = useAuth()
  const [sessions, setSessions] = useState<DeviceSession[] | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [message, setMessage] = useState<string | null>(null)
  const [now, setNow] = useState(() => new Date())

  const load = useCallback(async () => {
    try {
      const list = await client.listMySessions()
      setSessions(sortSessions(list))
      setNow(new Date())
      setError(null)
    } catch (err) {
      setError(viewerErrorText(err, 'Could not load your devices. Try again.'))
    }
  }, [client])

  useEffect(() => {
    void load()
  }, [load])

  const run = async (work: () => Promise<string | null>) => {
    setBusy(true)
    setError(null)
    setMessage(null)
    try {
      const done = await work()
      if (done) setMessage(done)
      await load()
    } catch (err) {
      setError(viewerErrorText(err, 'That didn’t work. Try again.'))
    } finally {
      setBusy(false)
    }
  }

  const signOutDevice = (s: DeviceSession) => {
    const name = deviceTitle(s)
    if (s.current) {
      if (window.confirm(DEVICES_COPY.thisBrowserConfirm)) void logout()
      return
    }
    if (!window.confirm(DEVICES_COPY.revokeConfirm(name))) return
    void run(async () => {
      try {
        await client.deleteMySession(s.id)
      } catch (err) {
        // Already signed out elsewhere: the list refresh shows it gone.
        if (!(err instanceof ApiError && err.status === 404)) throw err
      }
      return DEVICES_COPY.revokeDone(name)
    })
  }

  const signOutOthers = () => {
    if (!window.confirm(DEVICES_COPY.othersConfirm)) return
    void run(async () => {
      const res = await client.signOutOtherSessions()
      adoptTokens(res.accessToken, res.refreshToken, res.user)
      return DEVICES_COPY.othersDone
    })
  }

  const signOutEverywhere = () => {
    if (!window.confirm(DEVICES_COPY.everywhereConfirm)) return
    setBusy(true)
    setError(null)
    void (async () => {
      try {
        const res = await client.signOutOtherSessions()
        // Store what the server issued so logout below revokes the right one.
        adoptTokens(res.accessToken, res.refreshToken, res.user)
      } catch (err) {
        setError(viewerErrorText(err, 'Could not sign out your other devices. Try again.'))
        setBusy(false)
        return
      }
      await logout()
    })()
  }

  const others = sessions ? sessions.filter((s) => !s.current).length : 0

  return (
    <section className={styles.section} aria-labelledby="account-devices">
      <h2 id="account-devices" className={styles.sectionTitle}>
        Signed-in devices
      </h2>
      <p className={styles.text}>{DEVICES_COPY.lead}</p>

      {sessions === null && !error ? (
        <p className={styles.dim} role="status">
          Loading…
        </p>
      ) : null}

      {sessions && sessions.length > 0 ? (
        <ul className={styles.deviceList}>
          {sessions.map((s) => (
            <li key={s.id} className={styles.device}>
              <div className={styles.deviceText}>
                <p className={styles.deviceName}>
                  {deviceTitle(s)}
                  {s.current ? <span className={styles.badge}>This browser</span> : null}
                </p>
                <p className={styles.deviceMeta}>{deviceDetail(s, now)}</p>
              </div>
              <button
                type="button"
                className={`${styles.btn} ${styles.btnDanger}`}
                disabled={busy}
                onClick={() => signOutDevice(s)}
                aria-label={`Sign out ${deviceTitle(s)}`}
              >
                Sign out
              </button>
            </li>
          ))}
        </ul>
      ) : null}

      {error ? (
        <p className={styles.error} role="alert">
          {error}
        </p>
      ) : null}
      {message ? (
        <p className={styles.ok} role="status">
          {message}
        </p>
      ) : null}

      <div className={styles.actions}>
        <button type="button" className={styles.btn} disabled={busy || others === 0} onClick={signOutOthers}>
          Sign out other devices
        </button>
        <button
          type="button"
          className={`${styles.btn} ${styles.btnDanger}`}
          disabled={busy}
          onClick={signOutEverywhere}
        >
          Sign out everywhere
        </button>
      </div>
    </section>
  )
}
