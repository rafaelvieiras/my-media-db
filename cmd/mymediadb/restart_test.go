package main

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestWaitGroupTimeout(t *testing.T) {
	t.Run("returns true when workers finish in time", func(t *testing.T) {
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			time.Sleep(5 * time.Millisecond)
		}()
		if !waitGroupTimeout(&wg, 2*time.Second) {
			t.Fatal("waitGroupTimeout = false, want true")
		}
	})

	t.Run("returns true immediately for an empty wait group", func(t *testing.T) {
		var wg sync.WaitGroup
		start := time.Now()
		if !waitGroupTimeout(&wg, 2*time.Second) {
			t.Fatal("waitGroupTimeout = false, want true")
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Errorf("waitGroupTimeout on empty group took %s", elapsed)
		}
	})

	t.Run("returns false on timeout without blocking", func(t *testing.T) {
		var wg sync.WaitGroup
		wg.Add(1)
		release := make(chan struct{})
		go func() {
			defer wg.Done()
			<-release
		}()
		start := time.Now()
		if waitGroupTimeout(&wg, 20*time.Millisecond) {
			t.Fatal("waitGroupTimeout = true, want false for a stuck worker")
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Errorf("waitGroupTimeout blocked for %s after its bound", elapsed)
		}
		close(release)
		if !waitGroupTimeout(&wg, 2*time.Second) {
			t.Fatal("worker did not finish after release")
		}
	})
}

func TestNewBootIDIsNonEmptyAndUnique(t *testing.T) {
	seen := make(map[string]bool, 100)
	for i := 0; i < 100; i++ {
		id := newBootID()
		if id == "" {
			t.Fatal("newBootID returned an empty id")
		}
		if seen[id] {
			t.Fatalf("newBootID returned duplicate id %q", id)
		}
		seen[id] = true
	}
}

func TestNewRestartTriggerIsNonBlockingAndCoalesces(t *testing.T) {
	ch := make(chan struct{}, 1)
	trigger := newRestartTrigger(ch)

	trigger()
	trigger() // second request before consumption coalesces; must not block
	if len(ch) != 1 {
		t.Fatalf("pending restart signals = %d, want 1", len(ch))
	}
	select {
	case <-ch:
	default:
		t.Fatal("restart trigger did not deliver a signal to the buffered channel")
	}

	// The channel is reusable after the boot loop consumed the request.
	trigger()
	select {
	case <-ch:
	default:
		t.Fatal("restart trigger did not deliver a second signal after draining")
	}

	// With no buffered slot and no receiver, the callback must return promptly
	// instead of blocking the HTTP handler.
	unbuffered := make(chan struct{})
	done := make(chan struct{})
	go func() {
		newRestartTrigger(unbuffered)()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("newRestartTrigger blocked on an unbuffered channel without a receiver")
	}
}

func TestAwaitBootEvent(t *testing.T) {
	t.Run("restart trigger", func(t *testing.T) {
		restartCh := make(chan struct{}, 1)
		newRestartTrigger(restartCh)()
		event, err := awaitBootEvent(make(chan error, 1), restartCh, make(chan struct{}))
		if err != nil {
			t.Fatalf("awaitBootEvent error = %v, want nil", err)
		}
		if event != bootEventRestart {
			t.Errorf("awaitBootEvent event = %v, want bootEventRestart", event)
		}
	})

	t.Run("signal cancellation", func(t *testing.T) {
		ctxDone := make(chan struct{})
		close(ctxDone)
		event, err := awaitBootEvent(make(chan error, 1), make(chan struct{}), ctxDone)
		if err != nil {
			t.Fatalf("awaitBootEvent error = %v, want nil", err)
		}
		if event != bootEventSignal {
			t.Errorf("awaitBootEvent event = %v, want bootEventSignal", event)
		}
	})

	t.Run("server error", func(t *testing.T) {
		listenErr := errors.New("bind failed")
		serverErr := make(chan error, 1)
		serverErr <- listenErr
		event, err := awaitBootEvent(serverErr, make(chan struct{}), make(chan struct{}))
		if !errors.Is(err, listenErr) {
			t.Fatalf("awaitBootEvent error = %v, want %v", err, listenErr)
		}
		if event != bootEventServerStopped {
			t.Errorf("awaitBootEvent event = %v, want bootEventServerStopped", event)
		}
	})

	t.Run("server stopped without error", func(t *testing.T) {
		serverErr := make(chan error, 1)
		serverErr <- nil
		event, err := awaitBootEvent(serverErr, make(chan struct{}), make(chan struct{}))
		if err != nil {
			t.Fatalf("awaitBootEvent error = %v, want nil", err)
		}
		if event != bootEventServerStopped {
			t.Errorf("awaitBootEvent event = %v, want bootEventServerStopped", event)
		}
	})
}
