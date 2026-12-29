import { useCallback, useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { getHealth, restartSystem, type Health } from '@/lib/api'

// In-app restart flow (ADR-0062): POST /api/v1/system/restart answers 202,
// then the caller polls GET /api/v1/health until the FRESH instance answers
// `ok`. The old server can still answer `ok` while it drains, so the flow
// captures the current `boot_id` BEFORE the POST and only accepts a response
// whose `boot_id` differs. When the server does not expose `boot_id` (older
// binary), it falls back to a successful `ok` probe after the initial delay.
// The timeout (60s) leaves room for the sequential boot of the bundled plugin
// and any external plugin children. Shared by the Plugins list banner, the
// detail banner and the automatic restart after enabling/disabling a plugin.

export const RESTART_INTERVAL_MS = 500
export const RESTART_TIMEOUT_MS = 60_000
// Each health probe is bounded so a socket that accepts but never answers
// cannot keep the polling loop past the advertised restart timeout.
export const RESTART_PROBE_TIMEOUT_MS = 5_000

export type RestartState = 'idle' | 'restarting' | 'restarted' | 'failed'

export interface RestartFlow {
  state: RestartState
  error: unknown
  restart: () => Promise<void>
  reset: () => void
}

// Minimal health shape the restart flow needs from GET /api/v1/health.
export type RestartHealth = Pick<Health, 'status' | 'boot_id'>
export type RestartHealthProbe = (
  signal?: AbortSignal,
) => Promise<RestartHealth>

function defaultSleep(ms: number): Promise<void> {
  return new Promise((resolve) => {
    setTimeout(resolve, ms)
  })
}

// probeWithTimeout bounds one health request. It aborts the fetch signal when
// the budget expires and rejects, so callers can keep polling within the
// overall restart timeout instead of waiting forever on a stuck socket.
export async function probeWithTimeout(
  probe: RestartHealthProbe,
  timeoutMs: number,
): Promise<RestartHealth> {
  const controller = new AbortController()
  let timer: ReturnType<typeof setTimeout> | undefined
  const timeout = new Promise<never>((_, reject) => {
    timer = setTimeout(() => {
      controller.abort()
      reject(new Error(`health probe timed out after ${timeoutMs}ms`))
    }, timeoutMs)
  })
  try {
    return await Promise.race([probe(controller.signal), timeout])
  } finally {
    if (timer !== undefined) clearTimeout(timer)
  }
}

export interface WaitForHealthyOptions {
  intervalMs?: number
  timeoutMs?: number
  probeTimeoutMs?: number
  // boot_id observed before POST /restart. When present, a response with the
  // same boot_id is the draining old instance and must be ignored.
  previousBootId?: string
  isCancelled?: () => boolean
  probe?: RestartHealthProbe
  sleep?: (ms: number) => Promise<void>
  now?: () => number
}

// waitForHealthy waits one interval before the first probe (the old server
// still answers while it drains), then polls until `status === 'ok'` from the
// fresh boot or the timeout expires. Exported with injectable probe/sleep/now
// so the timing and boot_id contract is tested without real waits.
export async function waitForHealthy({
  intervalMs = RESTART_INTERVAL_MS,
  timeoutMs = RESTART_TIMEOUT_MS,
  probeTimeoutMs = RESTART_PROBE_TIMEOUT_MS,
  previousBootId,
  isCancelled,
  probe = getHealth,
  sleep = defaultSleep,
  now = Date.now,
}: WaitForHealthyOptions = {}): Promise<boolean> {
  const deadline = now() + timeoutMs
  while (now() < deadline) {
    if (isCancelled?.()) return false
    // Always wait one interval first: gives the old instance time to stop
    // answering and is the "small delay" fallback for older servers that do
    // not expose boot_id. Never sleep past the overall deadline.
    await sleep(Math.min(intervalMs, Math.max(0, deadline - now())))
    if (isCancelled?.()) return false
    if (now() >= deadline) break
    try {
      const remaining = Math.max(1, deadline - now())
      const health = await probeWithTimeout(
        probe,
        Math.min(probeTimeoutMs, remaining),
      )
      if (health.status !== 'ok') continue
      // Same boot_id as before the restart: still the draining old instance.
      if (
        previousBootId &&
        health.boot_id &&
        health.boot_id === previousBootId
      ) {
        continue
      }
      // Either boot_id changed, or the server does not expose boot_id and the
      // delayed `ok` probe is accepted as the fallback.
      return true
    } catch {
      // still down/restarting: keep polling until the deadline.
    }
  }
  return false
}

export interface RestartFlowOptions {
  intervalMs?: number
  timeoutMs?: number
  probeTimeoutMs?: number
  probe?: RestartHealthProbe
  sleep?: (ms: number) => Promise<void>
  now?: () => number
  restartRequest?: () => Promise<unknown>
}

export function useRestartFlow(options: RestartFlowOptions = {}): RestartFlow {
  const {
    intervalMs,
    timeoutMs,
    probeTimeoutMs = RESTART_PROBE_TIMEOUT_MS,
    probe = getHealth,
    sleep = defaultSleep,
    now,
    restartRequest = restartSystem,
  } = options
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
      // Best-effort capture of the current boot id BEFORE asking for the
      // restart. If the probe fails, keep undefined: waitForHealthy then
      // falls back to accepting the first delayed `ok` response.
      let previousBootId: string | undefined
      try {
        previousBootId = (await probeWithTimeout(probe, probeTimeoutMs)).boot_id
      } catch {
        previousBootId = undefined
      }
      if (cancelledRef.current) return
      await restartRequest()
      const ok = await waitForHealthy({
        intervalMs,
        timeoutMs,
        probeTimeoutMs,
        previousBootId,
        probe,
        sleep,
        now,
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
  }, [
    queryClient,
    intervalMs,
    timeoutMs,
    probeTimeoutMs,
    probe,
    sleep,
    now,
    restartRequest,
  ])

  const reset = useCallback(() => {
    setState('idle')
    setError(null)
  }, [])

  return { state, error, restart, reset }
}
