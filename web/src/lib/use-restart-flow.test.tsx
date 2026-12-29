import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  RESTART_TIMEOUT_MS,
  probeWithTimeout,
  useRestartFlow,
  waitForHealthy,
  type RestartHealthProbe,
  type RestartFlowOptions,
} from '@/lib/use-restart-flow'

// The restart flow is timing-sensitive by nature. These tests inject the
// health probe, sleep/clock and restart request so both the boot_id contract
// and the hook state machine run instantly and deterministically, without
// real interval waits.

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('waitForHealthy', () => {
  it('ignores a premature ok from the old boot_id and accepts the new boot_id', async () => {
    let clock = 0
    const answers = [
      { status: 'ok', boot_id: 'boot-old' },
      { status: 'ok', boot_id: 'boot-old' },
      { status: 'ok', boot_id: 'boot-new' },
    ]
    const probe = vi.fn<RestartHealthProbe>(async () => {
      const next = answers.shift()
      if (!next) throw new Error('unexpected probe')
      return next
    })
    const sleep = vi.fn(async (ms: number) => {
      clock += ms
    })

    const ok = await waitForHealthy({
      previousBootId: 'boot-old',
      probe,
      sleep,
      now: () => clock,
      intervalMs: 100,
      timeoutMs: 1_000,
    })

    expect(ok).toBe(true)
    expect(probe).toHaveBeenCalledTimes(3)
    expect(sleep).toHaveBeenCalledTimes(3)
  })

  it('accepts an ok probe with a new boot_id on the first delayed probe', async () => {
    let clock = 0
    const probe = vi.fn(async () => ({
      status: 'ok',
      boot_id: 'boot-new',
    }))
    const sleep = vi.fn(async (ms: number) => {
      clock += ms
    })

    const ok = await waitForHealthy({
      previousBootId: 'boot-old',
      probe,
      sleep,
      now: () => clock,
      intervalMs: 100,
      timeoutMs: 1_000,
    })

    expect(ok).toBe(true)
    expect(sleep).toHaveBeenCalledWith(100)
    expect(probe).toHaveBeenCalledTimes(1)
  })

  it('falls back to a delayed ok probe when the server does not expose boot_id', async () => {
    const events: string[] = []
    const probe = vi.fn(async () => {
      events.push('probe')
      return { status: 'ok' }
    })
    const sleep = vi.fn(async () => {
      events.push('sleep')
    })

    const ok = await waitForHealthy({
      probe,
      sleep,
      now: () => 0,
      intervalMs: 100,
      timeoutMs: 1_000,
    })

    expect(ok).toBe(true)
    // The probe only happens after the initial delay (old server draining).
    expect(events).toEqual(['sleep', 'probe'])
  })

  it('accepts a delayed ok without boot_id even when a previous boot_id was captured', async () => {
    let clock = 0
    const probe = vi.fn(async () => ({ status: 'ok' }))
    const sleep = vi.fn(async (ms: number) => {
      clock += ms
    })

    const ok = await waitForHealthy({
      previousBootId: 'boot-old',
      probe,
      sleep,
      now: () => clock,
      intervalMs: 100,
      timeoutMs: 1_000,
    })

    expect(ok).toBe(true)
    expect(probe).toHaveBeenCalledTimes(1)
  })

  it('tolerates probe errors until the fresh boot answers', async () => {
    let clock = 0
    const probe = vi
      .fn<RestartHealthProbe>()
      .mockRejectedValueOnce(new Error('connection refused'))
      .mockResolvedValueOnce({ status: 'unhealthy' })
      .mockResolvedValueOnce({ status: 'ok', boot_id: 'boot-new' })
    const sleep = vi.fn(async (ms: number) => {
      clock += ms
    })

    const ok = await waitForHealthy({
      previousBootId: 'boot-old',
      probe,
      sleep,
      now: () => clock,
      intervalMs: 100,
      timeoutMs: 1_000,
    })

    expect(ok).toBe(true)
    expect(probe).toHaveBeenCalledTimes(3)
  })

  it('times out when the old boot_id keeps answering ok', async () => {
    let clock = 0
    const probe = vi.fn(async () => ({ status: 'ok', boot_id: 'boot-old' }))
    const sleep = vi.fn(async (ms: number) => {
      clock += ms
    })

    const ok = await waitForHealthy({
      previousBootId: 'boot-old',
      probe,
      sleep,
      now: () => clock,
      intervalMs: 200,
      timeoutMs: 1_000,
    })

    expect(ok).toBe(false)
    expect(probe).toHaveBeenCalledTimes(4)
    expect(sleep).toHaveBeenCalledTimes(5)
  })

  it('bounds a hanging probe with the probe timeout and aborts its signal', async () => {
    const signals: Array<AbortSignal | undefined> = []
    const probe = vi.fn<RestartHealthProbe>((signal) => {
      signals.push(signal)
      return new Promise(() => {})
    })

    await expect(probeWithTimeout(probe, 10)).rejects.toThrow(/timed out/)
    expect(signals[0]?.aborted).toBe(true)
  })

  it('does not let a hanging probe exceed the overall deadline', async () => {
    let clock = 0
    const probe = vi.fn<RestartHealthProbe>(() => new Promise(() => {}))
    const sleep = vi.fn(async (ms: number) => {
      clock += ms
    })

    const ok = await waitForHealthy({
      previousBootId: 'boot-old',
      probe,
      sleep,
      now: () => clock,
      intervalMs: 100,
      timeoutMs: 150,
      probeTimeoutMs: 100,
    })

    expect(ok).toBe(false)
    expect(probe).toHaveBeenCalledTimes(1)
    // The probe was bounded by the remaining deadline, not the larger budget.
    expect(clock).toBeLessThan(300)
  })

  it('times out when health never recovers', async () => {
    let clock = 0
    const probe = vi.fn(async () => {
      throw new Error('down')
    })
    const sleep = vi.fn(async (ms: number) => {
      clock += ms
    })

    const ok = await waitForHealthy({
      previousBootId: 'boot-old',
      probe,
      sleep,
      now: () => clock,
      intervalMs: 250,
      timeoutMs: 1_000,
    })

    expect(ok).toBe(false)
    expect(probe).toHaveBeenCalledTimes(3)
  })

  it('stops before waiting or probing when already cancelled', async () => {
    const probe = vi.fn(async () => ({ status: 'ok' }))
    const sleep = vi.fn(async () => {})

    const ok = await waitForHealthy({
      probe,
      sleep,
      isCancelled: () => true,
    })

    expect(ok).toBe(false)
    expect(sleep).not.toHaveBeenCalled()
    expect(probe).not.toHaveBeenCalled()
  })

  it('stops after the delay when cancelled during the wait', async () => {
    let cancelled = false
    const probe = vi.fn(async () => ({ status: 'ok' }))
    const sleep = vi.fn(async () => {
      cancelled = true
    })

    const ok = await waitForHealthy({
      probe,
      sleep,
      isCancelled: () => cancelled,
    })

    expect(ok).toBe(false)
    expect(sleep).toHaveBeenCalledTimes(1)
    expect(probe).not.toHaveBeenCalled()
  })
})

function setupHook(options: RestartFlowOptions) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return renderHook(() => useRestartFlow(options), { wrapper })
}

describe('useRestartFlow', () => {
  it('uses a timeout compatible with sequential plugin boot', () => {
    expect(RESTART_TIMEOUT_MS).toBeGreaterThanOrEqual(60_000)
  })

  it('captures the boot_id before the restart request and waits for a new boot', async () => {
    const events: string[] = []
    let captureDone = false
    const probe = vi.fn(async () => {
      if (!captureDone) {
        captureDone = true
        events.push('capture')
        return { status: 'ok', boot_id: 'boot-old' }
      }
      events.push('probe')
      return events.filter((e) => e === 'probe').length === 1
        ? { status: 'ok', boot_id: 'boot-old' }
        : { status: 'ok', boot_id: 'boot-new' }
    })
    const restartRequest = vi.fn(async () => {
      events.push('restart')
      return { status: 'restarting' }
    })
    let clock = 0
    const sleep = vi.fn(async (ms: number) => {
      clock += ms
    })

    const { result } = setupHook({
      probe,
      restartRequest,
      sleep,
      now: () => clock,
      intervalMs: 50,
      timeoutMs: 1_000,
    })

    expect(result.current.state).toBe('idle')
    await act(async () => {
      await result.current.restart()
    })

    expect(result.current.state).toBe('restarted')
    expect(events.slice(0, 2)).toEqual(['capture', 'restart'])
    // Premature ok with the old boot_id was ignored; the new boot completed.
    const firstProbeAfterRestart = events.indexOf('probe')
    expect(firstProbeAfterRestart).toBeGreaterThan(1)
    expect(probe).toHaveBeenCalledTimes(3)
    expect(restartRequest).toHaveBeenCalledTimes(1)
    expect(sleep).toHaveBeenCalledTimes(2)
  })

  it('treats a failed boot_id capture as best effort and still restarts', async () => {
    let calls = 0
    const probe = vi.fn(async () => {
      calls += 1
      if (calls === 1) throw new Error('health unavailable')
      return { status: 'ok', boot_id: 'boot-any' }
    })
    const restartRequest = vi.fn(async () => ({ status: 'restarting' }))
    let clock = 0
    const sleep = vi.fn(async (ms: number) => {
      clock += ms
    })

    const { result } = setupHook({
      probe,
      restartRequest,
      sleep,
      now: () => clock,
      intervalMs: 20,
      timeoutMs: 1_000,
    })

    await act(async () => {
      await result.current.restart()
    })

    expect(restartRequest).toHaveBeenCalledTimes(1)
    expect(result.current.state).toBe('restarted')
  })

  it('goes to failed when the fresh boot never answers before the timeout', async () => {
    const probe = vi.fn(async () => ({ status: 'ok', boot_id: 'boot-old' }))
    const restartRequest = vi.fn(async () => ({ status: 'restarting' }))
    let clock = 0
    const sleep = vi.fn(async (ms: number) => {
      clock += ms
    })

    const { result } = setupHook({
      probe,
      restartRequest,
      sleep,
      now: () => clock,
      intervalMs: 100,
      timeoutMs: 300,
    })

    await act(async () => {
      await result.current.restart()
    })

    expect(result.current.state).toBe('failed')
    expect(result.current.error).toBeNull()
  })

  it('exposes the restart request error when POST /system/restart fails', async () => {
    const probe = vi.fn(async () => ({ status: 'ok', boot_id: 'boot-old' }))
    const restartRequest = vi.fn(async () => {
      throw new Error('restart unavailable')
    })

    const { result } = setupHook({
      probe,
      restartRequest,
      sleep: async () => {},
      now: () => 0,
      intervalMs: 10,
      timeoutMs: 1_000,
    })

    await act(async () => {
      await result.current.restart()
    })

    expect(result.current.state).toBe('failed')
    expect(result.current.error).toBeInstanceOf(Error)
    expect((result.current.error as Error).message).toBe('restart unavailable')
  })

  it('can reset the failed state back to idle', async () => {
    const probe = vi.fn(async () => ({ status: 'ok', boot_id: 'boot-old' }))
    const restartRequest = vi.fn(async () => {
      throw new Error('restart unavailable')
    })
    const { result } = setupHook({
      probe,
      restartRequest,
      sleep: async () => {},
      now: () => 0,
      intervalMs: 10,
      timeoutMs: 1_000,
    })

    await act(async () => {
      await result.current.restart()
    })
    expect(result.current.state).toBe('failed')
    act(() => {
      result.current.reset()
    })
    expect(result.current.state).toBe('idle')
    expect(result.current.error).toBeNull()
  })

  it('does not send the restart request when unmounted during the boot_id capture', async () => {
    const capture = deferred<{ status: string; boot_id: string }>()
    const probe = vi.fn<RestartHealthProbe>(() => capture.promise)
    const restartRequest = vi.fn(async () => ({ status: 'restarting' }))
    const { result, unmount } = setupHook({
      probe,
      restartRequest,
      sleep: async () => {},
      now: () => 0,
    })

    let pending: Promise<void> | undefined
    act(() => {
      pending = result.current.restart()
    })
    unmount()
    await act(async () => {
      capture.resolve({ status: 'ok', boot_id: 'boot-old' })
      await pending
    })

    expect(restartRequest).not.toHaveBeenCalled()
  })
})
