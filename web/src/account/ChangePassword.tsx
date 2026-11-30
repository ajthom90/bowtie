import { useState, type FormEvent } from 'react'
import { ApiError } from '../api/client'
import { viewerErrorText } from '../api/errorText'
import { useAuth } from '../auth/AuthContext'
import { DEVICES_COPY, MIN_PASSWORD_LENGTH, passwordProblem } from './devicesModel'
import styles from './Account.module.css'

type Props = {
  /** Called after a change, so the device list can reload. */
  onChanged?: () => void
}

/** Account → Change password. Other devices are signed out; this one stays. */
export function ChangePassword({ onChanged }: Props) {
  const { client, user, adoptTokens } = useAuth()
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [confirm, setConfirm] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [message, setMessage] = useState<string | null>(null)

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setMessage(null)
    const problem = passwordProblem(current, next, confirm)
    if (problem) {
      setError(problem)
      return
    }
    setBusy(true)
    setError(null)
    try {
      const res = await client.changePassword(current, next)
      adoptTokens(res.accessToken, res.refreshToken, res.user)
      setCurrent('')
      setNext('')
      setConfirm('')
      setMessage(DEVICES_COPY.passwordDone)
      onChanged?.()
    } catch (err) {
      setError(
        err instanceof ApiError && err.status === 403
          ? DEVICES_COPY.wrongCurrent
          : viewerErrorText(err, 'Could not change your password. Try again.'),
      )
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className={styles.section} aria-labelledby="account-password">
      <h2 id="account-password" className={styles.sectionTitle}>
        Change password
      </h2>
      <p className={styles.text}>{DEVICES_COPY.passwordLead}</p>
      <form className={styles.form} onSubmit={(e) => void submit(e)} noValidate>
        {/* Lets password managers file the new password under this account. */}
        <input type="hidden" name="username" autoComplete="username" value={user?.username ?? ''} readOnly />
        <label className={styles.field}>
          <span className={styles.copyLabel}>Current password</span>
          <input
            className={styles.input}
            type="password"
            autoComplete="current-password"
            value={current}
            onChange={(e) => setCurrent(e.target.value)}
          />
        </label>
        <label className={styles.field}>
          <span className={styles.copyLabel}>New password</span>
          <input
            className={styles.input}
            type="password"
            autoComplete="new-password"
            minLength={MIN_PASSWORD_LENGTH}
            value={next}
            onChange={(e) => setNext(e.target.value)}
            aria-describedby="account-password-hint"
          />
        </label>
        <span id="account-password-hint" className={styles.dim}>
          At least {MIN_PASSWORD_LENGTH} characters.
        </span>
        <label className={styles.field}>
          <span className={styles.copyLabel}>New password again</span>
          <input
            className={styles.input}
            type="password"
            autoComplete="new-password"
            value={confirm}
            onChange={(e) => setConfirm(e.target.value)}
          />
        </label>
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
          <button type="submit" className={`${styles.btn} ${styles.btnPrimary}`} disabled={busy}>
            {busy ? 'Changing…' : 'Change password'}
          </button>
        </div>
      </form>
    </section>
  )
}
