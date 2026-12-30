package musicbrainz

import (
	"fmt"
	"sync"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/provider"
)

const (
	// circuitBreakerThreshold is the number of consecutive failed operations that
	// opens the breaker. One operation is one getMB call that exhausted all its
	// attempts on 503 -- counting at the operation level keeps the existing retry
	// behavior intact while bounding how many full retry cycles a run can burn.
	circuitBreakerThreshold = 3
	// circuitBreakerCooldown is how long the breaker stays open before allowing a
	// single HALF-OPEN probe through. While the probe is in flight every other call
	// still fails fast; its success closes the breaker and its failure reopens it
	// for another full cooldown from that moment.
	circuitBreakerCooldown = 30 * time.Second
)

// errCircuitOpen is returned fast by getMB while the breaker is open, without any
// HTTP request or retry. It wraps provider.ErrUnavailable so callers can tell a
// provider outage apart from a normal match failure.
var errCircuitOpen = fmt.Errorf(
	"musicbrainz: circuit breaker open after consecutive 503 responses: %w",
	provider.ErrUnavailable,
)

type breakerState int

const (
	breakerClosed breakerState = iota
	breakerOpen
	breakerHalfOpen
)

// circuitBreaker bounds the time wasted against a MusicBrainz instance that keeps
// answering 503: after circuitBreakerThreshold consecutive failed operations it
// opens and fails fast for circuitBreakerCooldown. Once the cooldown elapses a
// single half-open probe is allowed through: success closes the breaker and
// failure reopens it, and stale completions from operations started before a
// transition are ignored through the epoch token. Any successful or non-503 HTTP
// answer resets the consecutive failure count immediately. The zero value is ready
// to use with the production defaults; threshold, cooldown and clock are injectable
// for deterministic tests.
type circuitBreaker struct {
	mu       sync.Mutex
	failures int
	// open mirrors state != breakerClosed and is kept for direct state assertions.
	open     bool
	state    breakerState
	openedAt time.Time
	// epoch increments on every breaker state transition. An operation acquires the
	// current epoch and may only report its outcome while that epoch is still
	// current, so a slow in-flight completion from before the breaker opened (or
	// from an earlier half-open probe) cannot reopen, close or re-stamp it.
	epoch uint64

	threshold int
	cooldown  time.Duration
	clock     func() time.Time
}

// allow reports whether a new getMB operation may proceed. When the breaker is
// open it fails fast until the cooldown has elapsed; after the cooldown it moves to
// half-open and lets one probe through. It is the simple boolean form of acquire
// for direct callers/tests; getMB uses acquire to keep the epoch token.
func (b *circuitBreaker) allow() bool {
	_, ok := b.acquire()
	return ok
}

// acquire reserves permission for one operation and returns the epoch token that
// must be passed to recordSuccessFor/recordFailureFor/release. In closed state
// every operation is allowed under the current epoch. While open it fails fast;
// once the cooldown has elapsed it transitions to half-open and allows exactly one
// probe under the new epoch.
func (b *circuitBreaker) acquire() (uint64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch b.state {
	case breakerClosed:
		return b.epoch, true
	case breakerOpen:
		if b.now().Sub(b.openedAt) >= b.cooldownOrDefault() {
			b.state = breakerHalfOpen
			b.epoch++
			return b.epoch, true
		}
		return 0, false
	default: // breakerHalfOpen: only the probe already in flight may proceed
		return 0, false
	}
}

// recordSuccess resets the consecutive failure count and closes the breaker
// unconditionally. getMB uses the epoch-checked recordSuccessFor instead.
func (b *circuitBreaker) recordSuccess() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closeLocked()
}

// recordSuccessFor reports a successful operation for the epoch it acquired. A
// stale token from before a state transition is ignored.
func (b *circuitBreaker) recordSuccessFor(epoch uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if epoch != b.epoch {
		return
	}
	switch b.state {
	case breakerClosed:
		b.failures = 0
		b.openedAt = time.Time{}
	case breakerHalfOpen:
		b.closeLocked()
	}
}

// recordFailure counts one failed operation and opens the breaker once the
// threshold is reached. Once already open it does nothing -- it never re-stamps
// openedAt nor grows the failure count. getMB uses the epoch-checked
// recordFailureFor instead.
func (b *circuitBreaker) recordFailure() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failureLocked()
}

// recordFailureFor reports a failed operation for the epoch it acquired. Stale
// tokens from operations started before the current transition are ignored, so a
// slow completion cannot reopen the breaker nor extend the cooldown window.
func (b *circuitBreaker) recordFailureFor(epoch uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if epoch != b.epoch {
		return
	}
	b.failureLocked()
}

// release lets go of an acquired epoch without reporting a provider outcome (I/O
// error or context cancellation during retries). A closed breaker keeps its state;
// an aborted half-open probe returns to open without changing openedAt, so the
// next call may probe again instead of leaving the breaker stuck half-open.
func (b *circuitBreaker) release(epoch uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if epoch != b.epoch {
		return
	}
	if b.state == breakerHalfOpen {
		b.state = breakerOpen
		b.open = true
		b.epoch++
	}
}

// failureLocked applies one failure to the current state. Closed counts toward the
// threshold; half-open reopens; open is a no-op so openedAt is never re-stamped.
func (b *circuitBreaker) failureLocked() {
	switch b.state {
	case breakerClosed:
		b.failures++
		if b.failures >= b.thresholdOrDefault() {
			b.openLocked()
		}
	case breakerHalfOpen:
		b.openLocked()
	case breakerOpen:
		// Already open: keep the original openedAt and failure count so an old
		// in-flight completion cannot push the cooldown window forward.
	}
}

// openLocked transitions to open and starts a fresh cooldown from now.
func (b *circuitBreaker) openLocked() {
	b.state = breakerOpen
	b.open = true
	b.failures = b.thresholdOrDefault()
	b.openedAt = b.now()
	b.epoch++
}

// closeLocked transitions to closed, clearing the failure streak and cooldown.
func (b *circuitBreaker) closeLocked() {
	if b.state != breakerClosed {
		b.epoch++
	}
	b.state = breakerClosed
	b.open = false
	b.failures = 0
	b.openedAt = time.Time{}
}

func (b *circuitBreaker) now() time.Time {
	if b.clock != nil {
		return b.clock()
	}
	return time.Now()
}

func (b *circuitBreaker) thresholdOrDefault() int {
	if b.threshold > 0 {
		return b.threshold
	}
	return circuitBreakerThreshold
}

func (b *circuitBreaker) cooldownOrDefault() time.Duration {
	if b.cooldown > 0 {
		return b.cooldown
	}
	return circuitBreakerCooldown
}
