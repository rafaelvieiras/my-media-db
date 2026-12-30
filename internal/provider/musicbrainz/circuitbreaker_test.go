package musicbrainz

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/provider"
)

// TestCircuitBreakerOpensAfterConsecutive503AndFailsFast covers the core of the
// breaker: once circuitBreakerThreshold operations exhaust their retries on 503,
// the breaker opens and the next operation fails fast with errCircuitOpen without
// making any HTTP request (no rate-limit slot, no retry burned).
func TestCircuitBreakerOpensAfterConsecutive503AndFailsFast(t *testing.T) {
	srv, calls := servidorContadorMB(t, "/artist/breaker-artist", []int{http.StatusServiceUnavailable})
	defer srv.Close()
	c := clientComBackoffFake(srv.URL)

	for i := 0; i < circuitBreakerThreshold; i++ {
		_, err := c.BuscarDetalhe(context.Background(), "breaker-artist", "artista", nil)
		if err == nil {
			t.Fatalf("call %d: expected error from persistent 503", i+1)
		}
		if errors.Is(err, errCircuitOpen) {
			t.Fatalf("call %d: breaker opened too early: %v", i+1, err)
		}
	}

	wantCalls := int32(circuitBreakerThreshold * tentativasMB)
	if got := atomic.LoadInt32(calls); got != wantCalls {
		t.Fatalf("calls while breaker closed = %d, want %d", got, wantCalls)
	}

	_, err := c.BuscarDetalhe(context.Background(), "breaker-artist", "artista", nil)
	if !errors.Is(err, errCircuitOpen) {
		t.Fatalf("err = %v, want errCircuitOpen (fast-fail while open)", err)
	}
	if !errors.Is(err, provider.ErrUnavailable) {
		t.Fatalf("err = %v, want provider.ErrUnavailable", err)
	}
	if got := atomic.LoadInt32(calls); got != wantCalls {
		t.Fatalf("calls after fast-fail = %d, want %d (no HTTP request while open)", got, wantCalls)
	}
}

// TestCircuitBreakerResetsOnSuccess proves a successful operation resets the
// consecutive failure count: two failures, one success, then two more failures
// still hit the network instead of fast-failing on the third accumulated failure.
func TestCircuitBreakerResetsOnSuccess(t *testing.T) {
	fail := []int{http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable}
	ok := []int{http.StatusOK}
	statuses := append([]int{}, fail...)
	statuses = append(statuses, fail...)
	statuses = append(statuses, ok...)
	statuses = append(statuses, fail...)
	statuses = append(statuses, fail...)
	statuses = append(statuses, ok...)

	srv, calls := servidorContadorMB(t, "/artist/reset-artist", statuses)
	defer srv.Close()
	c := clientComBackoffFake(srv.URL)

	for i, wantErr := range []bool{true, true, false, true, true, false} {
		_, err := c.BuscarDetalhe(context.Background(), "reset-artist", "artista", nil)
		if wantErr && err == nil {
			t.Fatalf("call %d: expected error", i+1)
		}
		if !wantErr && err != nil {
			t.Fatalf("call %d: unexpected error %v", i+1, err)
		}
		if errors.Is(err, errCircuitOpen) {
			t.Fatalf("call %d: breaker opened despite the success reset: %v", i+1, err)
		}
	}
	if got, want := atomic.LoadInt32(calls), int32(len(statuses)); got != want {
		t.Fatalf("server calls = %d, want %d (all calls reached the server)", got, want)
	}
}

// TestCircuitBreakerResetsAfterCooldown covers the cooldown with half-open
// single-probe semantics: while open and before the cooldown elapses the call
// fast-fails; after an injected clock jump past the cooldown exactly one probe
// reaches the server, and its success closes the breaker.
func TestCircuitBreakerResetsAfterCooldown(t *testing.T) {
	var statuses []int
	for i := 0; i < circuitBreakerThreshold*tentativasMB; i++ {
		statuses = append(statuses, http.StatusServiceUnavailable)
	}
	statuses = append(statuses, http.StatusOK)
	srv, calls := servidorContadorMB(t, "/artist/cooldown-artist", statuses)
	defer srv.Close()
	c := clientComBackoffFake(srv.URL)

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.breaker.clock = func() time.Time { return now }
	c.breaker.cooldown = time.Minute

	for i := 0; i < circuitBreakerThreshold; i++ {
		if _, err := c.BuscarDetalhe(context.Background(), "cooldown-artist", "artista", nil); err == nil {
			t.Fatalf("call %d: expected error", i+1)
		}
	}
	openCalls := atomic.LoadInt32(calls)

	if _, err := c.BuscarDetalhe(context.Background(), "cooldown-artist", "artista", nil); !errors.Is(err, errCircuitOpen) {
		t.Fatalf("before cooldown: err = %v, want errCircuitOpen", err)
	}
	if got := atomic.LoadInt32(calls); got != openCalls {
		t.Fatalf("calls before cooldown = %d, want %d (still open)", got, openCalls)
	}

	now = now.Add(time.Minute + time.Second)
	if _, err := c.BuscarDetalhe(context.Background(), "cooldown-artist", "artista", nil); err != nil {
		t.Fatalf("after cooldown: unexpected error %v", err)
	}
	if got := atomic.LoadInt32(calls); got != openCalls+1 {
		t.Fatalf("calls after cooldown = %d, want %d (probe reached the server)", got, openCalls+1)
	}
	c.breaker.mu.Lock()
	open := c.breaker.open
	c.breaker.mu.Unlock()
	if open {
		t.Fatal("breaker should be closed after cooldown and successful probe")
	}
}

// TestCircuitBreakerHalfOpenSingleProbeReopensOnFailure covers the half-open
// probe failure path: only one probe reaches the server, a failed probe reopens
// the breaker for a fresh full cooldown from the probe's completion, and the
// following call fails fast again without touching the server.
func TestCircuitBreakerHalfOpenSingleProbeReopensOnFailure(t *testing.T) {
	statuses := []int{
		http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
		http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
		http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
		http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
	}
	srv, calls := servidorContadorMB(t, "/artist/reopen-artist", statuses)
	defer srv.Close()
	c := clientComBackoffFake(srv.URL)

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.breaker.clock = func() time.Time { return now }
	c.breaker.cooldown = time.Minute

	for i := 0; i < circuitBreakerThreshold; i++ {
		if _, err := c.BuscarDetalhe(context.Background(), "reopen-artist", "artista", nil); err == nil {
			t.Fatalf("call %d: expected error", i+1)
		}
	}
	now = now.Add(time.Minute + time.Second)
	if _, err := c.BuscarDetalhe(context.Background(), "reopen-artist", "artista", nil); err == nil {
		t.Fatal("probe: expected error from persistent 503")
	}
	if got := atomic.LoadInt32(calls); got != int32(len(statuses)) {
		t.Fatalf("server calls = %d, want %d (one full probe retry cycle)", got, len(statuses))
	}
	c.breaker.mu.Lock()
	open := c.breaker.open
	openedAt := c.breaker.openedAt
	c.breaker.mu.Unlock()
	if !open {
		t.Fatal("breaker should be open again after a failed half-open probe")
	}
	if !openedAt.Equal(now) {
		t.Fatalf("openedAt = %v, want %v (fresh cooldown from the failed probe)", openedAt, now)
	}
	if _, err := c.BuscarDetalhe(context.Background(), "reopen-artist", "artista", nil); !errors.Is(err, errCircuitOpen) {
		t.Fatalf("after failed probe: err = %v, want errCircuitOpen", err)
	}
	if got := atomic.LoadInt32(calls); got != int32(len(statuses)) {
		t.Fatalf("calls after reopen = %d, want %d (fast-fail)", got, len(statuses))
	}
}

// TestCircuitBreakerStaleCompletionCannotExtendCooldown proves an in-flight
// operation that started before the breaker opened cannot re-stamp openedAt nor
// reset/close the breaker when it finishes later.
func TestCircuitBreakerStaleCompletionCannotExtendCooldown(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	b := &circuitBreaker{
		threshold: circuitBreakerThreshold,
		cooldown:  time.Minute,
		clock:     func() time.Time { return now },
	}
	staleEpoch, ok := b.acquire()
	if !ok {
		t.Fatal("initial acquire should be allowed")
	}
	openingEpoch, ok := b.acquire()
	if !ok {
		t.Fatal("second initial acquire should be allowed")
	}
	for i := 0; i < circuitBreakerThreshold; i++ {
		b.recordFailureFor(openingEpoch)
	}
	if !b.open {
		t.Fatal("breaker should be open after threshold failures")
	}
	openedAt := b.openedAt

	now = now.Add(30 * time.Second)
	b.recordFailureFor(staleEpoch)
	b.recordSuccessFor(staleEpoch)

	b.mu.Lock()
	open := b.open
	gotOpenedAt := b.openedAt
	failures := b.failures
	b.mu.Unlock()
	if !open {
		t.Fatal("stale completion must not close the breaker")
	}
	if !gotOpenedAt.Equal(openedAt) {
		t.Fatalf("openedAt = %v, want %v (stale completion must not re-stamp it)", gotOpenedAt, openedAt)
	}
	if failures != circuitBreakerThreshold {
		t.Fatalf("failures = %d, want %d (stale completion must not mutate it)", failures, circuitBreakerThreshold)
	}

	now = openedAt.Add(time.Minute + time.Second)
	if _, ok := b.acquire(); !ok {
		t.Fatal("cooldown should have elapsed from the original openedAt")
	}
}

// TestCircuitBreakerRecordFailureWhileOpenKeepsOpenedAt covers the direct
// recordFailure contract: once already open it must not mutate openedAt or
// extend the cooldown window.
func TestCircuitBreakerRecordFailureWhileOpenKeepsOpenedAt(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	b := &circuitBreaker{
		threshold: 2,
		cooldown:  time.Minute,
		clock:     func() time.Time { return now },
	}
	b.recordFailure()
	b.recordFailure()
	if !b.open {
		t.Fatal("breaker should be open after threshold failures")
	}
	openedAt := b.openedAt
	now = now.Add(10 * time.Second)
	b.recordFailure()
	if b.openedAt != openedAt {
		t.Fatalf("openedAt = %v, want %v (recordFailure while open must not re-stamp)", b.openedAt, openedAt)
	}
}

// TestCircuitBreaker502And504Reset503Streak proves 502/504 retry exhaustion is
// transient but does NOT count as a 503 failure: it breaks the consecutive-503
// streak so the breaker stays closed one failure short of the threshold.
func TestCircuitBreaker502And504Reset503Streak(t *testing.T) {
	for _, resetStatus := range []int{http.StatusBadGateway, http.StatusGatewayTimeout} {
		t.Run(fmt.Sprintf("status-%d", resetStatus), func(t *testing.T) {
			statuses := []int{
				// two exhausted 503 operations: one short of opening
				http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
				http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
				// 502/504 exhaustion: must reset the 503 streak
				resetStatus, resetStatus, resetStatus,
				// two more exhausted 503 operations: still below threshold thanks to the reset
				http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
				http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
				http.StatusOK,
			}
			srv, calls := servidorContadorMB(t, "/artist/reset-transient-artist", statuses)
			defer srv.Close()
			c := clientComBackoffFake(srv.URL)

			for i := 0; i < 5; i++ {
				_, err := c.BuscarDetalhe(context.Background(), "reset-transient-artist", "artista", nil)
				if err == nil {
					t.Fatalf("call %d: expected error", i+1)
				}
				if errors.Is(err, errCircuitOpen) {
					t.Fatalf("call %d: breaker opened despite the 502/504 reset: %v", i+1, err)
				}
			}
			if _, err := c.BuscarDetalhe(context.Background(), "reset-transient-artist", "artista", nil); err != nil {
				t.Fatalf("call after reset: unexpected error %v", err)
			}
			if got := atomic.LoadInt32(calls); got != int32(len(statuses)) {
				t.Fatalf("server calls = %d, want %d", got, len(statuses))
			}
		})
	}
}

// TestCircuitBreakerNonTransientStatusResets503Streak proves a non-transient
// HTTP answer (500, returned without retry) also breaks the consecutive-503
// streak instead of accumulating toward the threshold.
func TestCircuitBreakerNonTransientStatusResets503Streak(t *testing.T) {
	statuses := []int{
		http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
		http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
		http.StatusInternalServerError,
		http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
		http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
		http.StatusOK,
	}
	srv, calls := servidorContadorMB(t, "/artist/reset-nontransient-artist", statuses)
	defer srv.Close()
	c := clientComBackoffFake(srv.URL)

	for i := 0; i < 5; i++ {
		_, err := c.BuscarDetalhe(context.Background(), "reset-nontransient-artist", "artista", nil)
		if err == nil {
			t.Fatalf("call %d: expected error", i+1)
		}
		if errors.Is(err, errCircuitOpen) {
			t.Fatalf("call %d: breaker opened despite the non-transient reset: %v", i+1, err)
		}
	}
	if _, err := c.BuscarDetalhe(context.Background(), "reset-nontransient-artist", "artista", nil); err != nil {
		t.Fatalf("call after reset: unexpected error %v", err)
	}
	if got := atomic.LoadInt32(calls); got != int32(len(statuses)) {
		t.Fatalf("server calls = %d, want %d", got, len(statuses))
	}
}

// TestCircuitBreakerContextCancelDuringRetryDoesNotChangeState proves a context
// cancellation during the retry backoff releases the breaker permit without
// recording a failure or opening the breaker.
func TestCircuitBreakerContextCancelDuringRetryDoesNotChangeState(t *testing.T) {
	statuses := []int{
		http.StatusServiceUnavailable,
		http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
		http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable,
		http.StatusOK,
	}
	srv, calls := servidorContadorMB(t, "/artist/cancel-artist", statuses)
	defer srv.Close()
	c := clientComBackoffFake(srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	var canceled atomic.Bool
	c.lim.dormir = func(time.Duration) {
		if canceled.CompareAndSwap(false, true) {
			cancel()
		}
	}
	_, err := c.BuscarDetalhe(ctx, "cancel-artist", "artista", nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	c.lim.dormir = func(time.Duration) {}

	c.breaker.mu.Lock()
	open := c.breaker.open
	failures := c.breaker.failures
	c.breaker.mu.Unlock()
	if open || failures != 0 {
		t.Fatalf("breaker after cancellation: open=%v failures=%d, want closed with 0 failures", open, failures)
	}

	// Two more exhausted 503s still stay below the threshold because the canceled
	// call counted nothing; then a 200 must reach the server.
	for i := 0; i < 2; i++ {
		if _, err := c.BuscarDetalhe(context.Background(), "cancel-artist", "artista", nil); err == nil {
			t.Fatalf("call %d: expected error", i+1)
		}
	}
	if _, err := c.BuscarDetalhe(context.Background(), "cancel-artist", "artista", nil); err != nil {
		t.Fatalf("call after cancel: unexpected error %v", err)
	}
	if got := atomic.LoadInt32(calls); got != int32(len(statuses)) {
		t.Fatalf("server calls = %d, want %d", got, len(statuses))
	}
}

// TestCircuitBreakerConcurrentHalfOpenSingleProbe runs concurrent acquires after
// the cooldown: exactly one probe must be admitted while the others fail fast,
// and the probe success closes the breaker. Run under -race.
func TestCircuitBreakerConcurrentHalfOpenSingleProbe(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	b := &circuitBreaker{
		threshold: circuitBreakerThreshold,
		cooldown:  time.Minute,
		clock:     func() time.Time { return now },
	}
	epoch, ok := b.acquire()
	if !ok {
		t.Fatal("initial acquire should be allowed")
	}
	for i := 0; i < circuitBreakerThreshold; i++ {
		b.recordFailureFor(epoch)
	}
	if !b.open {
		t.Fatal("breaker should be open")
	}
	now = now.Add(time.Minute + time.Second)

	const goroutines = 32
	start := make(chan struct{})
	results := make(chan uint64, goroutines)
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if probeEpoch, allowed := b.acquire(); allowed {
				results <- probeEpoch
				return
			}
			results <- 0
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	var probeEpoch uint64
	allowed := 0
	for ep := range results {
		if ep != 0 {
			allowed++
			probeEpoch = ep
		}
	}
	if allowed != 1 {
		t.Fatalf("half-open probes allowed = %d, want 1", allowed)
	}
	if _, second := b.acquire(); second {
		t.Fatal("second probe admitted while the first is still in flight")
	}
	b.recordSuccessFor(probeEpoch)
	if b.open {
		t.Fatal("breaker should be closed after the probe success")
	}
	if ep, ok := b.acquire(); !ok || ep == 0 {
		t.Fatal("closed breaker should allow the next operation")
	}
}

// TestCircuitBreakerConcurrentOperationsRace stresses acquire/completion paths
// from many goroutines with a moving clock. Run under -race; the assertions check
// the state invariants after all goroutines finish.
func TestCircuitBreakerConcurrentOperationsRace(t *testing.T) {
	var nowNanos atomic.Int64
	nowNanos.Store(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano())
	b := &circuitBreaker{
		threshold: 2,
		cooldown:  10 * time.Millisecond,
		clock: func() time.Time {
			return time.Unix(0, nowNanos.Load())
		},
	}

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				epoch, ok := b.acquire()
				if !ok {
					continue
				}
				switch (g + i) % 3 {
				case 0:
					b.recordSuccessFor(epoch)
				case 1:
					b.recordFailureFor(epoch)
				default:
					b.release(epoch)
				}
			}
		}(g)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			nowNanos.Add(int64(5 * time.Millisecond))
		}
	}()
	wg.Wait()

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failures < 0 || b.failures > b.threshold {
		t.Fatalf("failures = %d, want within [0,%d]", b.failures, b.threshold)
	}
	if b.open != (b.state != breakerClosed) {
		t.Fatalf("open = %v inconsistent with state %v", b.open, b.state)
	}
	if b.open && b.openedAt.IsZero() {
		t.Fatal("open breaker must have a non-zero openedAt")
	}
	if !b.open && !b.openedAt.IsZero() {
		t.Fatal("closed breaker must clear openedAt")
	}
}

// TestCircuitBreakerSharedAcrossEntryPoints proves the breaker lives on the shared
// Client, not on a specific method: after one entry point opens it, every other
// MusicBrainz-backed call (the ones the scan and the reconciliation use) fails
// fast through the same breaker instead of retrying.
func TestCircuitBreakerSharedAcrossEntryPoints(t *testing.T) {
	srv, _ := servidorContadorMB(t, "/artist/artist-1", []int{http.StatusServiceUnavailable})
	defer srv.Close()
	c := clientComBackoffFake(srv.URL)

	for i := 0; i < circuitBreakerThreshold; i++ {
		if _, err := c.BuscarDetalhe(context.Background(), "artist-1", "artista", nil); err == nil {
			t.Fatalf("call %d: expected error", i+1)
		}
	}

	if _, err := c.Buscar(context.Background(), "any artist", "artista", ""); !errors.Is(err, errCircuitOpen) {
		t.Fatalf("Buscar err = %v, want errCircuitOpen", err)
	}
	if _, _, err := c.BuscarAlbumPorNome(context.Background(), "artist-1", "Any Album", provider.AlvoFaixaAlbum{}, nil); !errors.Is(err, errCircuitOpen) {
		t.Fatalf("BuscarAlbumPorNome err = %v, want errCircuitOpen", err)
	}
}
