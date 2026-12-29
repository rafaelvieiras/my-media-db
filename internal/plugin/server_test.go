package plugin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

type serveHarness struct {
	t     *testing.T
	in    *io.PipeWriter
	lines chan string
	done  chan error
}

func startServe(t *testing.T, ctx context.Context, cfg ServeConfig) *serveHarness {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	cfg.Stdin = inR
	cfg.Stdout = outW
	h := &serveHarness{
		t:     t,
		in:    inW,
		lines: make(chan string, 64),
		done:  make(chan error, 1),
	}
	go func() { h.done <- Serve(ctx, cfg) }()
	go func() {
		br := bufio.NewReader(outR)
		for {
			line, err := br.ReadString('\n')
			if len(line) > 0 {
				h.lines <- line
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
	})
	return h
}

func (h *serveHarness) send(raw string) {
	h.t.Helper()
	if _, err := io.WriteString(h.in, raw+"\n"); err != nil {
		h.t.Fatalf("write request: %v", err)
	}
}

func (h *serveHarness) next() map[string]any {
	h.t.Helper()
	select {
	case line := <-h.lines:
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			h.t.Fatalf("response is not JSON: %v (%q)", err, line)
		}
		return m
	case <-time.After(3 * time.Second):
		h.t.Fatal("timed out waiting for response")
		return nil
	}
}

func (h *serveHarness) waitDone() error {
	h.t.Helper()
	select {
	case err := <-h.done:
		return err
	case <-time.After(3 * time.Second):
		h.t.Fatal("timed out waiting for Serve to return")
		return nil
	}
}

func errorCode(m map[string]any) (int, string) {
	e, ok := m["error"].(map[string]any)
	if !ok {
		return 0, ""
	}
	code, _ := e["code"].(float64)
	msg, _ := e["message"].(string)
	return int(code), msg
}

func idOf(m map[string]any) any { return m["id"] }

type echoHandler struct {
	extra func(method string) (any, error, bool)
}

func (h echoHandler) Handle(_ context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case "echo":
		var v any
		if err := json.Unmarshal(params, &v); err != nil {
			return nil, err
		}
		return v, nil
	case "nilresult":
		return nil, nil
	case "badresult":
		return make(chan int), nil
	}
	if h.extra != nil {
		if res, err, handled := h.extra(method); handled {
			return res, err
		}
	}
	return nil, &Error{Code: CodeMethodNotFound, Message: "unknown method " + method}
}

func TestServeHandshakeAndDispatch(t *testing.T) {
	t.Parallel()
	var configuredRaw string
	h := startServe(t, context.Background(), ServeConfig{
		Name:         "svc",
		Version:      "2",
		Capabilities: []string{"a", "b"},
		OnConfigure: func(_ context.Context, raw json.RawMessage) error {
			if strings.Contains(string(raw), `"reject":true`) {
				return errors.New("rejected")
			}
			configuredRaw = string(raw)
			return nil
		},
		Handler: echoHandler{extra: func(method string) (any, error, bool) {
			switch method {
			case "fail":
				return nil, &Error{Code: -32001, Message: "missing", Data: json.RawMessage(`{"x":1}`)}, true
			case "plainfail":
				return nil, errors.New("boom"), true
			default:
				return nil, nil, false
			}
		}},
	})

	// Malformed JSON line.
	h.send("{not json")
	m := h.next()
	if idOf(m) != nil {
		t.Errorf("parse error id = %v, want null", idOf(m))
	}
	if code, _ := errorCode(m); code != CodeParseError {
		t.Errorf("parse error code = %d, want %d", code, CodeParseError)
	}

	// Wrong JSON-RPC envelope.
	h.send(`{"jsonrpc":"1.0","id":1,"method":"initialize","params":{"protocol":1}}`)
	m = h.next()
	if code, _ := errorCode(m); code != CodeInvalidRequest {
		t.Errorf("envelope error code = %d, want %d", code, CodeInvalidRequest)
	}

	// Call before initialize.
	h.send(`{"jsonrpc":"2.0","id":2,"method":"echo","params":{"a":1}}`)
	m = h.next()
	if code, _ := errorCode(m); code != CodeInvalidRequest {
		t.Errorf("before-init code = %d, want %d", code, CodeInvalidRequest)
	}

	// Protocol mismatch.
	h.send(`{"jsonrpc":"2.0","id":3,"method":"initialize","params":{"protocol":99}}`)
	m = h.next()
	if code, msg := errorCode(m); code != CodeIncompatibleProtocol || !strings.Contains(msg, "unsupported protocol 99") {
		t.Errorf("protocol mismatch = %d %q", code, msg)
	}

	// Successful initialize.
	h.send(`{"jsonrpc":"2.0","id":4,"method":"initialize","params":{"protocol":1}}`)
	m = h.next()
	res, ok := m["result"].(map[string]any)
	if !ok {
		t.Fatalf("initialize result = %v", m)
	}
	if res["name"] != "svc" || res["version"] != "2" || res["protocol"] != float64(1) {
		t.Errorf("unexpected manifest: %v", res)
	}
	caps, _ := res["capabilities"].([]any)
	if len(caps) != 2 || caps[0] != "a" || caps[1] != "b" {
		t.Errorf("capabilities = %v", res["capabilities"])
	}

	// Second initialize.
	h.send(`{"jsonrpc":"2.0","id":5,"method":"initialize","params":{"protocol":1}}`)
	if code, _ := errorCode(h.next()); code != CodeInvalidRequest {
		t.Errorf("second initialize code = %d", code)
	}

	// Configure required before other methods.
	h.send(`{"jsonrpc":"2.0","id":6,"method":"echo","params":{}}`)
	if code, _ := errorCode(h.next()); code != CodeConfigError {
		t.Errorf("unconfigured code = %d, want %d", code, CodeConfigError)
	}

	// Configure with invalid params.
	h.send(`{"jsonrpc":"2.0","id":7,"method":"configure","params":"bad"}`)
	if code, _ := errorCode(h.next()); code != CodeInvalidParams {
		t.Errorf("configure invalid params code = %d", code)
	}

	// Configure rejected.
	h.send(`{"jsonrpc":"2.0","id":8,"method":"configure","params":{"config":{"reject":true}}}`)
	if code, msg := errorCode(h.next()); code != CodeConfigError || msg != "rejected" {
		t.Errorf("rejected configure = %d %q", code, msg)
	}

	// Configure accepted.
	h.send(`{"jsonrpc":"2.0","id":9,"method":"configure","params":{"config":{"token":"t"}}}`)
	m = h.next()
	if _, bad := m["error"]; bad || idOf(m) != float64(9) {
		t.Errorf("configure response = %v", m)
	}
	if configuredRaw != `{"token":"t"}` {
		t.Errorf("OnConfigure got %q", configuredRaw)
	}

	// Echo params round trip.
	h.send(`{"jsonrpc":"2.0","id":10,"method":"echo","params":{"value":"hi"}}`)
	m = h.next()
	res, _ = m["result"].(map[string]any)
	if res["value"] != "hi" {
		t.Errorf("echo result = %v", m)
	}

	// Typed handler error preserves code and data.
	h.send(`{"jsonrpc":"2.0","id":11,"method":"fail"}`)
	m = h.next()
	if code, msg := errorCode(m); code != -32001 || msg != "missing" {
		t.Errorf("fail response = %v", m)
	}
	e := m["error"].(map[string]any)
	if data, _ := e["data"].(map[string]any); data["x"] != float64(1) {
		t.Errorf("fail data = %v", e["data"])
	}

	// Plain handler error becomes internal error.
	h.send(`{"jsonrpc":"2.0","id":12,"method":"plainfail"}`)
	if code, msg := errorCode(h.next()); code != CodeInternalError || msg != "boom" {
		t.Errorf("plainfail response = %d %q", code, msg)
	}

	// Unmarshalable result becomes internal error.
	h.send(`{"jsonrpc":"2.0","id":13,"method":"badresult"}`)
	if code, msg := errorCode(h.next()); code != CodeInternalError || !strings.Contains(msg, "encoding result") {
		t.Errorf("badresult response = %d %q", code, msg)
	}

	// Null result is emitted as result: null.
	h.send(`{"jsonrpc":"2.0","id":14,"method":"nilresult"}`)
	m = h.next()
	if v, ok := m["result"]; !ok || v != nil {
		t.Errorf("nilresult response = %v", m)
	}

	// Unknown method via handler default.
	h.send(`{"jsonrpc":"2.0","id":15,"method":"other","params":{}}`)
	if code, _ := errorCode(h.next()); code != CodeMethodNotFound {
		t.Errorf("unknown method code = %d", code)
	}

	// Shutdown answers and Serve returns nil.
	h.send(`{"jsonrpc":"2.0","id":16,"method":"shutdown"}`)
	m = h.next()
	if idOf(m) != float64(16) {
		t.Errorf("shutdown response = %v", m)
	}
	if err := h.waitDone(); err != nil {
		t.Errorf("Serve returned %v after shutdown", err)
	}
}

func TestServeConfigureNotification(t *testing.T) {
	t.Parallel()
	var got string
	h := startServe(t, context.Background(), ServeConfig{
		Name: "svc",
		OnConfigure: func(_ context.Context, raw json.RawMessage) error {
			got = string(raw)
			return nil
		},
		Handler: echoHandler{},
	})
	h.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol":1}}`)
	h.next()
	h.send(`{"jsonrpc":"2.0","method":"configure","params":{"config":{"k":"v"}}}`)
	h.send(`{"jsonrpc":"2.0","id":2,"method":"echo","params":{"ok":true}}`)
	m := h.next()
	if idOf(m) != float64(2) {
		t.Fatalf("unexpected response %v", m)
	}
	if got != `{"k":"v"}` {
		t.Errorf("configure notification applied %q", got)
	}
	h.send(`{"jsonrpc":"2.0","id":3,"method":"shutdown"}`)
	h.next()
	if err := h.waitDone(); err != nil {
		t.Errorf("Serve returned %v", err)
	}
}

func TestServeCancellation(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	canceled := make(chan struct{})
	h := startServe(t, context.Background(), ServeConfig{
		Name: "svc",
		Handler: HandlerFunc(func(ctx context.Context, method string, _ json.RawMessage) (any, error) {
			if method != "wait" {
				return method, nil
			}
			close(started)
			<-ctx.Done()
			close(canceled)
			return nil, ctx.Err()
		}),
	})
	h.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol":1}}`)
	h.next()
	h.send(`{"jsonrpc":"2.0","id":2,"method":"wait"}`)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not start")
	}
	h.send(`{"jsonrpc":"2.0","method":"cancel","params":{"id":2}}`)
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel notification did not cancel the handler context")
	}
	m := h.next()
	if idOf(m) != float64(2) {
		t.Errorf("canceled response id = %v", idOf(m))
	}
	if code, msg := errorCode(m); code != CodeInternalError || !strings.Contains(msg, "context canceled") {
		t.Errorf("canceled response = %d %q", code, msg)
	}
	// The server keeps serving after a canceled request.
	h.send(`{"jsonrpc":"2.0","id":3,"method":"ping"}`)
	m = h.next()
	if result, _ := m["result"].(string); result != "ping" {
		t.Errorf("ping after cancel = %v", m)
	}
	h.send(`{"jsonrpc":"2.0","id":4,"method":"shutdown"}`)
	h.next()
	if err := h.waitDone(); err != nil {
		t.Errorf("Serve returned %v", err)
	}
}

func TestServeOversizedRequestKeepsStreamAligned(t *testing.T) {
	t.Parallel()
	h := startServe(t, context.Background(), ServeConfig{
		Name:            "svc",
		Handler:         echoHandler{},
		MaxMessageBytes: 128,
	})
	h.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol":1}}`)
	h.next()
	big := `{"jsonrpc":"2.0","id":2,"method":"echo","params":{"value":"` + strings.Repeat("x", 400) + `"}}`
	h.send(big)
	m := h.next()
	if code, msg := errorCode(m); code != CodeParseError || !strings.Contains(msg, "size limit") {
		t.Errorf("oversized request response = %d %q", code, msg)
	}
	h.send(`{"jsonrpc":"2.0","id":3,"method":"echo","params":{"value":"small"}}`)
	m = h.next()
	res, _ := m["result"].(map[string]any)
	if res["value"] != "small" {
		t.Errorf("stream misaligned after oversized line: %v", m)
	}
	h.send(`{"jsonrpc":"2.0","id":4,"method":"shutdown"}`)
	h.next()
	if err := h.waitDone(); err != nil {
		t.Errorf("Serve returned %v", err)
	}
}

func TestServeEOFAndContextCancel(t *testing.T) {
	t.Parallel()
	h := startServe(t, context.Background(), ServeConfig{Name: "svc", Handler: echoHandler{}})
	if err := h.in.Close(); err != nil {
		t.Fatalf("close stdin: %v", err)
	}
	if err := h.waitDone(); err != nil {
		t.Errorf("EOF should be a clean stop, got %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	h2 := startServe(t, ctx, ServeConfig{Name: "svc", Handler: echoHandler{}})
	h2.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol":1}}`)
	h2.next()
	cancel()
	if err := h2.waitDone(); !errors.Is(err, context.Canceled) {
		t.Errorf("context cancel returned %v, want context.Canceled", err)
	}
}

func TestServeSlowConfigureCanBeCanceled(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	canceled := make(chan struct{})
	h := startServe(t, context.Background(), ServeConfig{
		Name: "svc",
		OnConfigure: func(ctx context.Context, raw json.RawMessage) error {
			if strings.Contains(string(raw), `"slow":true`) {
				close(started)
				<-ctx.Done()
				close(canceled)
				return ctx.Err()
			}
			return nil
		},
		Handler: echoHandler{},
	})
	h.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol":1}}`)
	h.next()
	h.send(`{"jsonrpc":"2.0","id":2,"method":"configure","params":{"config":{"slow":true}}}`)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("OnConfigure did not start")
	}
	h.send(`{"jsonrpc":"2.0","method":"cancel","params":{"id":2}}`)
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel notification was not processed while OnConfigure was running")
	}
	m := h.next()
	if idOf(m) != float64(2) {
		t.Fatalf("canceled configure response id = %v, want 2", idOf(m))
	}
	if code, msg := errorCode(m); code != CodeConfigError || !strings.Contains(msg, "context canceled") {
		t.Errorf("canceled configure response = %d %q", code, msg)
	}

	// The server keeps serving: a valid configure and a request still work.
	h.send(`{"jsonrpc":"2.0","id":3,"method":"configure","params":{"config":{"fast":true}}}`)
	if m := h.next(); idOf(m) != float64(3) {
		t.Fatalf("configure response = %v", m)
	}
	h.send(`{"jsonrpc":"2.0","id":4,"method":"echo","params":{"value":"ok"}}`)
	if res, _ := h.next()["result"].(map[string]any); res["value"] != "ok" {
		t.Errorf("echo after canceled configure = %v", res)
	}
	h.send(`{"jsonrpc":"2.0","id":5,"method":"shutdown"}`)
	h.next()
	if err := h.waitDone(); err != nil {
		t.Errorf("Serve returned %v", err)
	}
}

func TestServeSlowConfigureOrdersLaterRequests(t *testing.T) {
	t.Parallel()
	var (
		mu         sync.Mutex
		configured bool
	)
	h := startServe(t, context.Background(), ServeConfig{
		Name: "svc",
		OnConfigure: func(_ context.Context, raw json.RawMessage) error {
			if strings.Contains(string(raw), `"slow":true`) {
				time.Sleep(150 * time.Millisecond)
			}
			mu.Lock()
			configured = true
			mu.Unlock()
			return nil
		},
		Handler: HandlerFunc(func(_ context.Context, method string, _ json.RawMessage) (any, error) {
			if method != "configured" {
				return nil, &Error{Code: CodeMethodNotFound, Message: method}
			}
			mu.Lock()
			v := configured
			mu.Unlock()
			return v, nil
		}),
	})
	h.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol":1}}`)
	h.next()
	h.send(`{"jsonrpc":"2.0","method":"configure","params":{"config":{"slow":true}}}`)
	h.send(`{"jsonrpc":"2.0","id":2,"method":"configured"}`)
	m := h.next()
	if result, _ := m["result"].(bool); !result {
		t.Fatalf("request dispatched before pending configure completed: %v", m)
	}
	h.send(`{"jsonrpc":"2.0","id":3,"method":"shutdown"}`)
	h.next()
	if err := h.waitDone(); err != nil {
		t.Errorf("Serve returned %v", err)
	}
}

type blockingReadCloser struct {
	started  chan struct{}
	closed   chan struct{}
	readDone chan struct{}
	once     sync.Once
	closeOne sync.Once
	doneOnce sync.Once
}

func newBlockingReadCloser() *blockingReadCloser {
	return &blockingReadCloser{
		started:  make(chan struct{}),
		closed:   make(chan struct{}),
		readDone: make(chan struct{}),
	}
}

func (r *blockingReadCloser) Read(p []byte) (int, error) {
	r.once.Do(func() { close(r.started) })
	<-r.closed
	r.doneOnce.Do(func() { close(r.readDone) })
	return 0, io.ErrClosedPipe
}

func (r *blockingReadCloser) Close() error {
	r.closeOne.Do(func() { close(r.closed) })
	return nil
}

func TestServeStopsReaderOnCancel(t *testing.T) {
	t.Parallel()
	r := newBlockingReadCloser()
	outR, outW := io.Pipe()
	defer outR.Close()
	defer outW.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ServeConfig{Name: "svc", Handler: echoHandler{}, Stdin: r, Stdout: outW})
	}()
	select {
	case <-r.started:
	case <-time.After(2 * time.Second):
		t.Fatal("reader did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Serve returned %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return after context cancellation")
	}
	select {
	case <-r.closed:
	default:
		t.Error("Serve did not close Stdin to unblock its reader")
	}
	select {
	case <-r.readDone:
	default:
		t.Error("reader goroutine was still blocked after Serve returned")
	}
}

func TestServeHandlerRequiredAndDefaultProtocol(t *testing.T) {
	t.Parallel()
	if err := Serve(context.Background(), ServeConfig{}); err == nil {
		t.Error("Serve without Handler should fail")
	}
	done := make(chan error, 1)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() {
		done <- Serve(context.Background(), ServeConfig{
			Name:    "svc",
			Handler: echoHandler{},
			Stdin:   inR,
			Stdout:  outW,
		})
	}()
	go func() { _, _ = io.Copy(io.Discard, outR) }()
	if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol":1}}`+"\n"); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":2,"method":"shutdown"}`+"\n"); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = inW.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("default protocol Serve: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out")
	}
	_ = outR.Close()
}
