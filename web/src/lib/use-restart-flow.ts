import { useCallback, useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { getHealth, restartSystem } from '@/lib/api'

// In-app restart flow (ADR-0062): POST /api/v1/system/restart answers 202,
// then the caller polls GET /api/v1/health until the fresh instance answers
// `ok`. Bounded (~30s) so a failed restart never leaves the UI spinning
// forever. Shared by the Plugins list banner, the detail banner and the
// automatic restart after enabling/disabling a plugin.

export const RESTART_INTERVAL_MS = 500
export const RESTART_TIMEOUT_MS = 30_000

export type RestartState = 'idle' | 'restarting' | 'restarted' | 'failed'

export interface RestartFlow {
  state: RestartState
  error: unknown
  restart: () => Promise<void>
  reset: () => void
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => {
    setTimeout(resolve, ms)
  })
}

interface WaitForHealthyOptions {
  intervalMs?: number
  timeoutMs?: number
  isCancelled?: () => boolean
}

// waitForHealthy waits one interval before the first probe (the old server
// still answers while it drains), then polls until `status === 'ok'` or the
// timeout expires. Exported so the timing contract has a direct handle.
export async function waitForHealthy({
  intervalMs = RESTART_INTERVAL_MS,
  timeoutMs = RESTART_TIMEOUT_MS,
  isCancelled,
}: WaitForHealthyOptions = {}): Promise<boolean> {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    if (isCancelled?.()) return false
    await sleep(intervalMs)
    if (isCancelled?.()) return false
    try {
      const health = await getHealth()
      if (health.status === 'ok') {
        return true
      }
    } catch {
      // still down/restarting: keep polling until the deadline.
    }
  }
  return false
}

export function useRestartFlow(): RestartFlow {
  const queryClient = useQueryClient()
  const [state, setState] = useState<RestartState>('idle')
  const [error, setError] = useState<unknown>(null)
  const cancelledRef = useRef(false)
  const runningRef = useRef(false)

  useEffect(() => {
    cancelledRef.current = false
    return () => {
      cancelledRef.current = true
    }
  }, [])

  const restart = useCallback(async () => {
    if (runningRef.current) return
    runningRef.current = true
    setState('restarting')
    setError(null)
    try {
      await restartSystem()
      const ok = await waitForHealthy({
        isCancelled: () => cancelledRef.current,
      })
      if (cancelledRef.current) return
      if (!ok) {
        setState('failed')
        setError(null)
        return
      }
      // The whole application was restarted: refresh every active query
      // (the plugins list/detail, health, etc.) so the screen reflects the
      // fresh instance instead of the pre-restart cache.
      await queryClient.invalidateQueries()
      if (cancelledRef.current) return
      setState('restarted')
    } catch (err) {
      if (cancelledRef.current) return
      setError(err)
      setState('failed')
    } finally {
      runningRef.current = false
    }
  }, [queryClient])

  const reset = useCallback(() => {
    setState('idle')
    setError(null)
  }, [])

  return { state, error, restart, reset }
}
