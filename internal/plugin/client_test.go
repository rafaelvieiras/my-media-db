package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	fixtureBin string
	rawBin     string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "plugin-fixture-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "temp dir:", err)
		os.Exit(1)
	}
	fixtureBin = filepath.Join(dir, "fixture")
	rust := func(name, pkg string) {
		bin := filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-o", bin, pkg)
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "building %s: %v\n%s", name, err, out)
			_ = os.RemoveAll(dir)
			os.Exit(1)
		}
	}
	rust("fixture", "./testdata/fixture")
	rust("raw", "./testdata/raw")
	rawBin = filepath.Join(dir, "raw")
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func newTestClient(t *testing.T, cfg ClientConfig) *Client {
	t.Helper()
	if cfg.Path == "" {
		cfg.Path = fixtureBin
	}
	if cfg.RestartBackoff == 0 {
		cfg.RestartBackoff = 10 * time.Millisecond
	}
	if cfg.Stderr == nil {
		cfg.Stderr = &bytes.Buffer{}
	}
	if cfg.OnStart == nil {
		cfg.OnStart = func(ctx context.Context, call CallFunc) error {
			var res struct{}
			return call(ctx, "configure", map[string]any{"config": json.RawMessage(`{}`)}, &res)
		}
	}
	c, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestNewClientValidation(t *testing.T) {
	t.Parallel()
	if _, err := NewClient(ClientConfig{}); err == nil {
		t.Error("missing Path should fail")
	}
	if _, err := NewClient(ClientConfig{Path: "x", InitTimeout: -1}); err == nil {
		t.Error("negative InitTimeout should fail")
	}
	if _, err := NewClient(ClientConfig{Path: "x", InitParams: map[string]any{"bad": func() {}}}); err == nil {
		t.Error("unmarshalable InitParams should fail")
	}
	c, err := NewClient(ClientConfig{Path: "x"})
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	st := c.Status()
	if st.State != StateStopped || st.Restarts != 0 || !st.StartedAt.IsZero() {
		t.Errorf("unexpected initial status: %+v", st)
	}
	if c.Info().Name != "" {
		t.Errorf("initial info should be empty, got %+v", c.Info())
	}
}

func TestHandshakeCallStatusClose(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestClient(t, ClientConfig{})
	if err := c.EnsureStarted(ctx); err != nil {
		t.Fatalf("EnsureStarted: %v", err)
	}
	info := c.Info()
	if info.Name != "fixture" || info.Version != "1" || info.Protocol != ProtocolVersion || len(info.Capabilities) != 1 || info.Capabilities[0] != "demo" {
		t.Errorf("unexpected info: %+v", info)
	}
	st := c.Status()
	if st.State != StateRunning || st.Restarts != 0 || st.LastError != "" || st.StartedAt.IsZero() {
		t.Errorf("unexpected status: %+v", st)
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal status: %v", err)
	}
	for _, key := range []string{"state", "restarts", "started_at", "info"} {
		if !strings.Contains(string(raw), `"`+key+`"`) {
			t.Errorf("status JSON missing %q: %s", key, raw)
		}
	}

	var out map[string]any
	if err := c.Call(ctx, "echo", map[string]any{"value": "abc", "n": 7}, &out); err != nil {
		t.Fatalf("Call echo: %v", err)
	}
	if out["value"] != "abc" || out["n"] != float64(7) {
		t.Errorf("unexpected echo result: %v", out)
	}

	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if st := c.Status(); st.State != StateClosed {
		t.Errorf("status after close = %+v, want closed", st)
	}
	if err := c.Call(ctx, "echo", map[string]any{}, &out); !errors.Is(err, ErrClosed) {
		t.Errorf("Call after Close = %v, want ErrClosed", err)
	}
	if err := c.Restart(ctx); !errors.Is(err, ErrClosed) {
		t.Errorf("Restart after Close = %v, want ErrClosed", err)
	}
	if err := c.EnsureStarted(ctx); !errors.Is(err, ErrClosed) {
		t.Errorf("EnsureStarted after Close = %v, want ErrClosed", err)
	}
}

func TestConcurrentMultiplexedCalls(t *testing.T) {
	t.Parallel()
	c := newTestClient(t, ClientConfig{})
	const n = 24
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var out struct {
				Value string `json:"value"`
				N     int    `json:"n"`
			}
			params := map[string]any{"value": fmt.Sprintf("v-%d", i), "n": i}
			if err := c.Call(ctx, "echo", params, &out); err != nil {
				errs <- fmt.Errorf("call %d: %w", i, err)
				return
			}
			if out.Value != fmt.Sprintf("v-%d", i) || out.N != i {
				errs <- fmt.Errorf("call %d got %+v", i, out)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestContextCancellation(t *testing.T) {
	t.Parallel()
	c := newTestClient(t, ClientConfig{})
	if err := c.EnsureStarted(context.Background()); err != nil {
		t.Fatalf("EnsureStarted: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := c.Call(ctx, "slow", map[string]any{}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("slow call err = %v, want DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("cancellation took %v", elapsed)
	}
	var out map[string]any
	if err := c.Call(context.Background(), "echo", map[string]any{"value": "after"}, &out); err != nil {
		t.Fatalf("call after cancel: %v", err)
	}
	if out["value"] != "after" {
		t.Errorf("unexpected result %v", out)
	}

	canceled, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if err := c.Call(canceled, "echo", nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("pre-canceled call err = %v, want Canceled", err)
	}
}

func TestCrashAndRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestClient(t, ClientConfig{RestartBackoff: 20 * time.Millisecond})
	var pid1 int
	if err := c.Call(ctx, "pid", nil, &pid1); err != nil {
		t.Fatalf("pid: %v", err)
	}
	err := c.Call(ctx, "crash", nil, nil)
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodeTransport {
		t.Fatalf("crash err = %v, want transport error", err)
	}
	if st := c.Status(); st.State != StateStopped || st.LastError == "" {
		t.Errorf("status after crash = %+v, want stopped with last error", st)
	}
	deadline := time.Now().Add(3 * time.Second)
	var pid2 int
	for {
		err = c.Call(ctx, "pid", nil, &pid2)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("plugin did not restart: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid2 == pid1 {
		t.Errorf("expected a new process, pid stayed %d", pid1)
	}
	st := c.Status()
	if st.State != StateRunning || st.Restarts != 1 || st.LastError != "" {
		t.Errorf("status after restart = %+v", st)
	}
}

func TestRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestClient(t, ClientConfig{})
	var pid1, pid2 int
	if err := c.Call(ctx, "pid", nil, &pid1); err != nil {
		t.Fatalf("pid: %v", err)
	}
	if err := c.Restart(ctx); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if err := c.Call(ctx, "pid", nil, &pid2); err != nil {
		t.Fatalf("pid after restart: %v", err)
	}
	if pid2 == pid1 {
		t.Errorf("expected a new process, pid stayed %d", pid1)
	}
	if st := c.Status(); st.Restarts != 1 || st.State != StateRunning {
		t.Errorf("status after explicit restart = %+v", st)
	}
}

func TestOnStartConfigureAndRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cfg := func(call CallFunc, c context.Context) error {
		var res struct{}
		return call(c, "configure", map[string]any{"config": map[string]any{"token": "t1"}}, &res)
	}
	c := newTestClient(t, ClientConfig{OnStart: func(callCtx context.Context, call CallFunc) error {
		return cfg(call, callCtx)
	}})
	var got map[string]any
	if err := c.Call(ctx, "config", nil, &got); err != nil {
		t.Fatalf("config: %v", err)
	}
	if got["token"] != "t1" {
		t.Errorf("configured value = %v, want t1", got)
	}
	if err := c.Restart(ctx); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	got = nil
	if err := c.Call(ctx, "config", nil, &got); err != nil {
		t.Fatalf("config after restart: %v", err)
	}
	if got["token"] != "t1" {
		t.Errorf("value after restart = %v, want t1", got)
	}
}

func TestOnStartFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestClient(t, ClientConfig{
		RestartBackoff: time.Second,
		OnStart: func(context.Context, CallFunc) error {
			return &Error{Code: CodeConfigError, Message: "bad config"}
		},
	})
	err := c.EnsureStarted(ctx)
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodeConfigError {
		t.Fatalf("EnsureStarted err = %v, want config error", err)
	}
	st := c.Status()
	if st.State != StateStopped || st.LastError != "bad config" {
		t.Errorf("status = %+v", st)
	}
	err = c.EnsureStarted(ctx)
	if !errors.As(err, &pe) || pe.Code != CodeTransport || !strings.Contains(pe.Message, "restarting") {
		t.Errorf("immediate retry err = %v, want restarting transport error", err)
	}
}

func TestInitializeTimeout(t *testing.T) {
	t.Parallel()
	c := newTestClient(t, ClientConfig{
		Env:         append(os.Environ(), "FIXTURE_INIT_DELAY_MS=500"),
		InitTimeout: 40 * time.Millisecond,
	})
	start := time.Now()
	err := c.EnsureStarted(context.Background())
	if err == nil {
		t.Fatal("expected initialize timeout")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("initialize timeout took %v", elapsed)
	}
	if st := c.Status(); st.LastError == "" {
		t.Errorf("expected last error recorded, got %+v", st)
	}
}

func TestProtocolMismatch(t *testing.T) {
	t.Parallel()
	c := newTestClient(t, ClientConfig{ProtocolVersion: 2})
	err := c.EnsureStarted(context.Background())
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodeIncompatibleProtocol {
		t.Fatalf("err = %v, want incompatible protocol", err)
	}
	if !strings.Contains(pe.Message, "unsupported protocol 2") {
		t.Errorf("message = %q", pe.Message)
	}
}

func TestMalformedResponseFailsSession(t *testing.T) {
	t.Parallel()
	c := newTestClient(t, ClientConfig{})
	err := c.Call(context.Background(), "malformed", nil, nil)
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodeTransport {
		t.Fatalf("err = %v, want transport error", err)
	}
	if !strings.Contains(pe.Message, "decoding plugin response") {
		t.Errorf("message = %q", pe.Message)
	}
}

func TestOversizedResponse(t *testing.T) {
	t.Parallel()
	c := newTestClient(t, ClientConfig{MaxMessageBytes: 512})
	err := c.Call(context.Background(), "big", nil, nil)
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodeTransport {
		t.Fatalf("err = %v, want transport error", err)
	}
	if !strings.Contains(pe.Message, "exceeds size limit") {
		t.Errorf("message = %q", pe.Message)
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestStderrForwardedAndTailInCrash(t *testing.T) {
	t.Parallel()
	logs := &lockedBuffer{}
	c := newTestClient(t, ClientConfig{Stderr: logs})
	if err := c.Call(context.Background(), "stderr", nil, nil); err != nil {
		t.Fatalf("stderr call: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for !strings.Contains(logs.String(), "fixture-log-line") {
		if time.Now().After(deadline) {
			t.Fatalf("stderr not forwarded, got %q", logs.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(logs.String(), "plugin fixture: fixture-log-line") {
		t.Errorf("stderr prefix missing: %q", logs.String())
	}
	err := c.Call(context.Background(), "failwithlog", nil, nil)
	var pe *Error
	if !errors.As(err, &pe) || !strings.Contains(pe.Message, "boom-line") {
		t.Errorf("crash error = %v, want tail with boom-line", err)
	}
}

func TestDecodeResultError(t *testing.T) {
	t.Parallel()
	c := newTestClient(t, ClientConfig{})
	var n int
	err := c.Call(context.Background(), "echo", map[string]any{"value": "x"}, &n)
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodeTransport || !strings.Contains(pe.Message, "decoding plugin result") {
		t.Fatalf("err = %v, want decode transport error", err)
	}
	var out map[string]any
	if err := c.Call(context.Background(), "echo", map[string]any{"value": "ok"}, &out); err != nil {
		t.Fatalf("client unusable after decode error: %v", err)
	}
}

func TestDecodeErrorKeepsSessionAndBackoff(t *testing.T) {
	t.Parallel()
	c := newTestClient(t, ClientConfig{RestartBackoff: 40 * time.Millisecond})
	ctx := context.Background()
	var pid1 int
	if err := c.Call(ctx, "pid", nil, &pid1); err != nil {
		t.Fatalf("pid: %v", err)
	}
	var n int
	err := c.Call(ctx, "echo", map[string]any{"value": "x"}, &n)
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodeTransport || !strings.Contains(pe.Message, "decoding plugin result") {
		t.Fatalf("decode err = %v", err)
	}
	st := c.Status()
	if st.State != StateRunning || st.LastError != "" {
		t.Errorf("status after decode error = %+v, want running with empty last error", st)
	}
	c.mu.Lock()
	next, backoff := c.next, c.backoff
	c.mu.Unlock()
	if !next.IsZero() {
		t.Errorf("decode error scheduled a restart at %v", next)
	}
	if backoff != c.baseBackoff {
		t.Errorf("decode error changed backoff to %v, want %v", backoff, c.baseBackoff)
	}
	var pid2 int
	if err := c.Call(ctx, "pid", nil, &pid2); err != nil {
		t.Fatalf("pid after decode error: %v", err)
	}
	if pid2 != pid1 {
		t.Errorf("session was replaced: pid %d -> %d", pid1, pid2)
	}
}

func TestStalledChildDoesNotBlockCancelCloseOrRestart(t *testing.T) {
	t.Parallel()
	big := map[string]any{"value": strings.Repeat("x", 2<<20)}

	t.Run("cancel and close", func(t *testing.T) {
		t.Parallel()
		c := newTestClient(t, ClientConfig{Path: rawBin})
		if err := c.Call(context.Background(), "stallread", nil, nil); err != nil {
			t.Fatalf("stallread: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- c.Call(ctx, "echo", big, nil) }()
		select {
		case err := <-done:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("stalled call err = %v, want DeadlineExceeded", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Call blocked on stdin write while child stopped reading")
		}
		closed := make(chan struct{})
		go func() {
			_ = c.Close()
			close(closed)
		}()
		select {
		case <-closed:
		case <-time.After(6 * time.Second):
			t.Fatal("Close blocked after stdin write stalled")
		}
	})

	t.Run("restart", func(t *testing.T) {
		t.Parallel()
		c := newTestClient(t, ClientConfig{Path: rawBin})
		if err := c.Call(context.Background(), "stallread", nil, nil); err != nil {
			t.Fatalf("stallread: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		err := c.Call(ctx, "echo", big, nil)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("stalled call err = %v, want DeadlineExceeded", err)
		}
		restarted := make(chan error, 1)
		go func() {
			rctx, rcancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer rcancel()
			restarted <- c.Restart(rctx)
		}()
		select {
		case err := <-restarted:
			if err != nil {
				t.Fatalf("Restart: %v", err)
			}
		case <-time.After(8 * time.Second):
			t.Fatal("Restart blocked after stdin write stalled")
		}
		if err := c.Call(context.Background(), "ping", nil, nil); err != nil {
			t.Fatalf("Call after restart: %v", err)
		}
	})
}

func TestReplyThenExitIsNotLost(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestClient(t, ClientConfig{Path: rawBin})
	for i := 0; i < 20; i++ {
		var out map[string]any
		if err := c.Call(ctx, "replythenexit", nil, &out); err != nil {
			t.Fatalf("iteration %d: reply lost when child exited: %v", i, err)
		}
		if out["value"] != "bye" {
			t.Fatalf("iteration %d: unexpected result %v", i, out)
		}
		if err := c.Restart(ctx); err != nil {
			t.Fatalf("iteration %d: Restart: %v", i, err)
		}
	}
}

func TestCallCurrentDuringRestartAndAfterClose(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestClient(t, ClientConfig{Path: rawBin})
	if err := c.Call(ctx, "stallread", nil, nil); err != nil {
		t.Fatalf("stallread: %v", err)
	}
	restarted := make(chan error, 1)
	go func() {
		rctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		restarted <- c.Restart(rctx)
	}()
	deadline := time.Now().Add(3 * time.Second)
	for c.Status().State == StateRunning {
		if time.Now().After(deadline) {
			t.Fatal("Restart never cleared the old session")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := c.CallCurrent(ctx, "ping", nil, nil); !errors.Is(err, ErrNoSession) {
		t.Fatalf("CallCurrent during Restart = %v, want ErrNoSession", err)
	}
	if err := <-restarted; err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if err := c.CallCurrent(ctx, "ping", nil, nil); err != nil {
		t.Fatalf("CallCurrent after Restart: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := c.CallCurrent(ctx, "ping", nil, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("CallCurrent after Close = %v, want ErrClosed", err)
	}
}

func TestConcurrentRestartNeverReportsClosed(t *testing.T) {
	t.Parallel()
	c := newTestClient(t, ClientConfig{})
	ctx := context.Background()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				var out map[string]any
				err := c.Call(ctx, "echo", map[string]any{"value": "v"}, &out)
				if errors.Is(err, ErrClosed) {
					errCh <- fmt.Errorf("spurious ErrClosed during Restart: %w", err)
					return
				}
			}
		}()
	}
	for i := 0; i < 8; i++ {
		if err := c.Restart(ctx); err != nil {
			t.Fatalf("Restart %d: %v", i, err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	close(stop)
	wg.Wait()
	select {
	case err := <-errCh:
		t.Fatal(err)
	default:
	}
}

func TestStderrLineIsBounded(t *testing.T) {
	t.Parallel()
	logs := &lockedBuffer{}
	s := &session{tail: newTail(maxStderrTail)}
	long := strings.Repeat("x", 1<<20) + "TAILMARK\n"
	s.stderrLoop(strings.NewReader(long), logs, "/bin/fake")
	out := logs.String()
	if len(out) > 4*maxStderrLineBytes+128 {
		t.Fatalf("forwarded stderr line is unbounded: %d bytes", len(out))
	}
	if !strings.Contains(out, "TAILMARK") {
		t.Errorf("long stderr line lost its tail: %q", out[len(out)-32:])
	}
	if !strings.Contains(s.tail.String(), "TAILMARK") {
		t.Errorf("stderr tail buffer lost the end of the line")
	}
}

func TestHandlerErrorsAndBadResult(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newTestClient(t, ClientConfig{})
	var pe *Error
	if err := c.Call(ctx, "fail", nil, nil); !errors.As(err, &pe) || pe.Code != -32001 || string(pe.Data) != `{"detail":"x"}` {
		t.Errorf("typed handler error = %#v", err)
	}
	pe = nil
	if err := c.Call(ctx, "plainfail", nil, nil); !errors.As(err, &pe) || pe.Code != CodeInternalError || !strings.Contains(pe.Message, "plain failure") {
		t.Errorf("plain handler error = %v", err)
	}
	pe = nil
	if err := c.Call(ctx, "badresult", nil, nil); !errors.As(err, &pe) || pe.Code != CodeInternalError || !strings.Contains(pe.Message, "encoding result") {
		t.Errorf("bad result error = %v", err)
	}
	pe = nil
	if err := c.Call(ctx, "unknown_method", nil, nil); !errors.As(err, &pe) || pe.Code != CodeMethodNotFound {
		t.Errorf("unknown method error = %v", err)
	}
	var out any
	if err := c.Call(ctx, "nilresult", nil, &out); err != nil {
		t.Errorf("nil result call: %v", err)
	}
	err := c.Call(ctx, "echo", func() {}, &out)
	if err == nil {
		t.Error("unmarshalable params should error")
	}
	if err := c.Call(ctx, "echo", map[string]any{"value": "still"}, &out); err != nil {
		t.Errorf("client unusable after params error: %v", err)
	}
}
