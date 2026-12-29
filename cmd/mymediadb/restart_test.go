package main

import (
	"errors"
	"testing"
	"time"
)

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
