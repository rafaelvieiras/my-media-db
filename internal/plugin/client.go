package plugin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultInitTimeout    = 15 * time.Second
	defaultRestartBackoff = time.Second
	maxRestartBackoff     = 30 * time.Second
	maxStderrTail         = 4096
	shutdownGrace         = 2 * time.Second
)

// CallFunc sends one request on the session that just finished initialize.
// It is handed to ClientConfig.OnStart so the host can apply configuration
// before any other caller reaches the fresh child.
type CallFunc func(ctx context.Context, method string, params, result any) error

// ClientConfig configures one host-side plugin process. Path is executed
// directly (never through a shell) with Args.
type ClientConfig struct {
	Path            string
	Args            []string
	Env             []string // nil inherits the host environment
	InitParams      map[string]any
	ProtocolVersion int           // default ProtocolVersion
	InitTimeout     time.Duration // default 15s
	RestartBackoff  time.Duration // default 1s; capped at 30s
	Stderr          io.Writer     // default log.Writer()
	MaxMessageBytes int           // default 16 MiB
	// OnStart runs after every successful initialize, before the session
	// serves other calls. Returning an error rejects the fresh process (the
	// error is reported to the caller and a restart is scheduled).
	OnStart func(ctx context.Context, call CallFunc) error
}

// Info is the manifest a plugin returns in its initialize reply.
type Info struct {
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Protocol     int      `json:"protocol"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// State is the lifecycle state reported by Client.Status.
type State string

const (
	StateStopped State = "stopped"
	StateRunning State = "running"
	StateClosed  State = "closed"
)

// Status is a snapshot of a plugin process.
type Status struct {
	State     State     `json:"state"`
	Restarts  int       `json:"restarts"`
	LastError string    `json:"last_error,omitempty"`
	StartedAt time.Time `json:"started_at,omitempty"`
	Info      Info      `json:"info"`
}

// Client is one configured plugin executable. It starts the child on demand,
// multiplexes concurrent calls by id, restarts a crashed child after a
// bounded backoff and owns the process until Close. It is safe for concurrent
// use.
type Client struct {
	cfg         ClientConfig
	initParams  json.RawMessage
	baseBackoff time.Duration

	startMu sync.Mutex // serializes process start/initialize/restart
	mu      sync.Mutex // guards the fields below
	sess    *session
	closed  bool
	info    Info
	started bool
	backoff time.Duration
	next    time.Time
	restart int
	lastErr string
	startAt time.Time

	nextID atomic.Int64
}

// NewClient validates cfg and builds a Client. The child is not started until
// the first EnsureStarted or Call.
func NewClient(cfg ClientConfig) (*Client, error) {
	if cfg.Path == "" {
		return nil, errors.New("plugin: Path is required")
	}
	if cfg.ProtocolVersion == 0 {
		cfg.ProtocolVersion = ProtocolVersion
	}
	if cfg.InitTimeout == 0 {
		cfg.InitTimeout = defaultInitTimeout
	}
	if cfg.InitTimeout < 0 {
		return nil, errors.New("plugin: InitTimeout must not be negative")
	}
	if cfg.RestartBackoff == 0 {
		cfg.RestartBackoff = defaultRestartBackoff
	}
	if cfg.RestartBackoff < 0 {
		cfg.RestartBackoff = time.Millisecond
	}
	if cfg.Stderr == nil {
		cfg.Stderr = log.Writer()
	}
	if cfg.Env == nil {
		cfg.Env = os.Environ()
	}
	if cfg.MaxMessageBytes <= 0 {
		cfg.MaxMessageBytes = defaultMaxMessageBytes
	}
	params := map[string]any{"protocol": cfg.ProtocolVersion}
	for k, v := range cfg.InitParams {
		params[k] = v
	}
	params["protocol"] = cfg.ProtocolVersion
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("plugin: encoding InitParams: %w", err)
	}
	return &Client{
		cfg:         cfg,
		initParams:  raw,
		baseBackoff: cfg.RestartBackoff,
		backoff:     cfg.RestartBackoff,
	}, nil
}

// Info returns the manifest from the most recent successful initialize.
func (c *Client) Info() Info {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.info
}

// Status reports the process state, restart count, last error, last successful
// start time and manifest.
func (c *Client) Status() Status {
	c.mu.Lock()
	s := c.sess
	st := Status{
		Info:      c.info,
		Restarts:  c.restart,
		LastError: c.lastErr,
		StartedAt: c.startAt,
	}
	closed := c.closed
	c.mu.Unlock()
	if s != nil {
		if s.isAlive() {
			st.State = StateRunning
			return st
		}
		st.State = StateStopped
		if de := s.deadError(); de != nil && st.LastError == "" {
			st.LastError = de.Error()
		}
		return st
	}
	if closed {
		st.State = StateClosed
		if st.LastError == "" {
			st.LastError = "plugin is closed"
		}
		return st
	}
	st.State = StateStopped
	return st
}

// EnsureStarted starts the child and performs the initialize handshake (and
// OnStart) when no process is running. A crash starts a fresh child only
// after the restart backoff has elapsed.
func (c *Client) EnsureStarted(ctx context.Context) error {
	c.startMu.Lock()
	defer c.startMu.Unlock()
	return c.startLocked(ctx)
}

// Call sends one JSON-RPC request and decodes its result into result when it
// is non-nil. A crash or broken pipe returns *Error with CodeTransport; an
// ended context returns the context error promptly and sends cancel to the
// plugin. Calls after Close return ErrClosed.
func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.EnsureStarted(ctx); err != nil {
		return err
	}
	c.mu.Lock()
	s := c.sess
	c.mu.Unlock()
	if s == nil {
		return ErrClosed
	}
	err := s.call(ctx, method, params, result)
	if err != nil {
		var pe *Error
		if errors.As(err, &pe) && pe.Code == CodeTransport {
			c.noteTransportFailure(s, pe.Message)
		}
		return err
	}
	c.mu.Lock()
	if c.sess == s {
		c.lastErr = ""
	}
	c.mu.Unlock()
	return nil
}

// Restart stops the current child (if any) and starts and initializes a fresh
// one immediately, ignoring the restart backoff. In-flight calls fail with a
// transport error. It returns ErrClosed after Close.
func (c *Client) Restart(ctx context.Context) error {
	c.startMu.Lock()
	defer c.startMu.Unlock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrClosed
	}
	old := c.sess
	c.sess = nil
	c.backoff = c.baseBackoff
	c.next = time.Time{}
	c.mu.Unlock()
	if old != nil {
		old.closeGraceful()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.startLocked(ctx)
}

// Close shuts the plugin down: it sends shutdown, closes stdin,
// waits briefly and kills a surviving child. It is idempotent; calls after it
// return ErrClosed.
func (c *Client) Close() error {
	c.startMu.Lock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		c.startMu.Unlock()
		return nil
	}
	c.closed = true
	s := c.sess
	c.sess = nil
	c.mu.Unlock()
	c.startMu.Unlock()
	if s != nil {
		s.closeGraceful()
	}
	return nil
}

// startLocked is EnsureStarted under startMu.
func (c *Client) startLocked(ctx context.Context) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrClosed
	}
	if s := c.sess; s != nil && s.isAlive() {
		c.mu.Unlock()
		return nil
	}
	old := c.sess
	next := c.next
	wait := c.backoff
	c.mu.Unlock()
	if old != nil {
		old.kill()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !next.IsZero() && time.Now().Before(next) {
		return &Error{
			Code:    CodeTransport,
			Message: fmt.Sprintf("plugin restarting after a failure; retry in %s", time.Until(next).Round(time.Millisecond)),
		}
	}

	s, err := c.spawn()
	if err != nil {
		msg := "starting plugin: " + err.Error()
		c.noteStartFailure(wait, msg)
		return &Error{Code: CodeTransport, Message: msg}
	}
	initCtx, cancel := context.WithTimeout(ctx, c.cfg.InitTimeout)
	defer cancel()
	var info Info
	if err := s.call(initCtx, "initialize", c.initParams, &info); err != nil {
		s.kill()
		msg := err.Error()
		var pe *Error
		if errors.As(err, &pe) {
			if pe.Message != "" {
				msg = pe.Message
			}
			c.noteStartFailure(wait, msg)
			return pe
		}
		wrapped := fmt.Errorf("plugin: initializing plugin: %w", err)
		c.noteStartFailure(wait, wrapped.Error())
		return wrapped
	}
	if info.Protocol != c.cfg.ProtocolVersion {
		s.kill()
		msg := fmt.Sprintf("plugin negotiated protocol %d, want %d", info.Protocol, c.cfg.ProtocolVersion)
		c.noteStartFailure(wait, msg)
		return &Error{Code: CodeIncompatibleProtocol, Message: msg}
	}
	if c.cfg.OnStart != nil {
		call := func(ctx context.Context, method string, params, result any) error {
			return s.call(ctx, method, params, result)
		}
		if err := c.cfg.OnStart(initCtx, call); err != nil {
			s.kill()
			var pe *Error
			if errors.As(err, &pe) {
				c.noteStartFailure(wait, pe.Error())
				return pe
			}
			wrapped := fmt.Errorf("plugin: starting plugin: %w", err)
			c.noteStartFailure(wait, wrapped.Error())
			return wrapped
		}
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		s.kill()
		return ErrClosed
	}
	c.sess = s
	c.info = info
	c.backoff = c.baseBackoff
	c.next = time.Time{}
	if c.started {
		c.restart++
	} else {
		c.started = true
	}
	c.startAt = time.Now()
	c.lastErr = ""
	c.mu.Unlock()
	return nil
}

func (c *Client) noteStartFailure(wait time.Duration, msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if wait <= 0 {
		wait = defaultRestartBackoff
	}
	c.next = time.Now().Add(wait)
	c.backoff = min(wait*2, maxRestartBackoff)
	c.lastErr = msg
}

// noteCrash schedules the restart backoff when the child dies unexpectedly.
func (c *Client) noteCrash(s *session, reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.sess != s {
		return
	}
	c.lastErr = reason
	if c.next.IsZero() {
		c.next = time.Now().Add(c.backoff)
		c.backoff = min(c.backoff*2, maxRestartBackoff)
	}
}

func (c *Client) noteTransportFailure(s *session, msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.sess != s {
		return
	}
	c.lastErr = msg
	if c.next.IsZero() {
		c.next = time.Now().Add(c.backoff)
		c.backoff = min(c.backoff*2, maxRestartBackoff)
	}
}

func (c *Client) spawn() (*session, error) {
	cmd := exec.Command(c.cfg.Path, c.cfg.Args...)
	cmd.Env = c.cfg.Env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, err
	}
	s := &session{
		cmd:     cmd,
		stdin:   stdin,
		nextID:  &c.nextID,
		pending: make(map[int64]chan callResult),
		alive:   true,
		done:    make(chan struct{}),
		reaped:  make(chan struct{}),
		tail:    newTail(maxStderrTail),
	}
	s.onDeath = func(reason string) { c.noteCrash(s, reason) }
	go s.readLoop(stdout, c.cfg.MaxMessageBytes)
	go s.stderrLoop(stderr, c.cfg.Stderr, c.cfg.Path)
	go s.waitLoop()
	return s, nil
}

type callResult struct {
	result json.RawMessage
	err    error
}

type session struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	nextID  *atomic.Int64
	onDeath func(reason string)

	writeMu sync.Mutex
	mu      sync.Mutex
	pending map[int64]chan callResult
	alive   bool
	deadErr error
	done    chan struct{}
	reaped  chan struct{}
	once    sync.Once
	tail    *tailBuffer
}

func (s *session) isAlive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.alive
}

func (s *session) deadError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deadErr
}

func (s *session) waitLoop() {
	err := s.cmd.Wait()
	close(s.reaped)
	reason := "plugin process exited"
	if err != nil {
		reason = "plugin process exited: " + err.Error()
	}
	s.fail(reason)
}

func (s *session) readLoop(r io.Reader, max int) {
	br := bufio.NewReader(r)
	for {
		line, err := readLine(br, max)
		if err != nil {
			switch {
			case errors.Is(err, errLineTooLong):
				s.fail("plugin response exceeds size limit")
			case errors.Is(err, io.EOF):
				s.fail("plugin closed stdout")
			default:
				s.fail("reading plugin response: " + err.Error())
			}
			return
		}
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var resp rpcResponseIn
		if err := json.Unmarshal(line, &resp); err != nil {
			s.fail("decoding plugin response: " + err.Error())
			return
		}
		if resp.JSONRPC != "2.0" {
			s.fail("plugin sent a response without jsonrpc 2.0")
			return
		}
		s.mu.Lock()
		ch := s.pending[resp.ID]
		delete(s.pending, resp.ID)
		s.mu.Unlock()
		if ch == nil {
			continue
		}
		if resp.Error != nil {
			ch <- callResult{err: resp.Error}
		} else {
			ch <- callResult{result: resp.Result}
		}
	}
}

func (s *session) stderrLoop(r io.Reader, dst io.Writer, path string) {
	name := filepath.Base(path)
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			s.tail.Write([]byte(line))
			if dst != nil {
				trimmed := strings.TrimRight(line, "\r\n")
				stderrWriteMu.Lock()
				_, _ = fmt.Fprintf(dst, "plugin %s: %s\n", name, trimmed)
				stderrWriteMu.Unlock()
			}
		}
		if err != nil {
			return
		}
	}
}

// stderrWriteMu serializes forwarding plugin stderr into a shared log writer.
var stderrWriteMu sync.Mutex

func (s *session) fail(reason string) {
	s.once.Do(func() {
		s.mu.Lock()
		s.alive = false
		pending := s.pending
		s.pending = make(map[int64]chan callResult)
		msg := reason
		if tail := strings.TrimSpace(s.tail.String()); tail != "" {
			msg += ": " + tail
		}
		err := &Error{Code: CodeTransport, Message: msg}
		s.deadErr = err
		s.mu.Unlock()
		close(s.done)
		for _, ch := range pending {
			select {
			case ch <- callResult{err: err}:
			default:
			}
		}
		if s.onDeath != nil {
			s.onDeath(reason)
		}
	})
}

func (s *session) call(ctx context.Context, method string, params, result any) error {
	rawParams, err := marshalParams(params)
	if err != nil {
		return err
	}
	id := s.nextID.Add(1)
	idCopy := id
	req, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: &idCopy, Method: method, Params: rawParams})
	if err != nil {
		return fmt.Errorf("plugin: encoding request: %w", err)
	}
	req = append(req, '\n')

	s.mu.Lock()
	if !s.alive {
		err := s.deadErr
		s.mu.Unlock()
		if err != nil {
			return err
		}
		return &Error{Code: CodeTransport, Message: "plugin is not running"}
	}
	ch := make(chan callResult, 1)
	s.pending[id] = ch
	s.mu.Unlock()

	s.writeMu.Lock()
	_, werr := s.stdin.Write(req)
	s.writeMu.Unlock()
	if werr != nil {
		s.removePending(id)
		s.fail("writing to plugin: " + werr.Error())
		if err := s.deadError(); err != nil {
			return err
		}
		return &Error{Code: CodeTransport, Message: "writing to plugin: " + werr.Error()}
	}

	select {
	case res := <-ch:
		return finishCall(res, result)
	case <-ctx.Done():
		select {
		case res := <-ch:
			return finishCall(res, result)
		default:
		}
		if s.removePending(id) {
			_ = s.writeNotification("cancel", cancelParams{ID: id})
		}
		return ctx.Err()
	}
}

func finishCall(res callResult, result any) error {
	if res.err != nil {
		return res.err
	}
	if result == nil || len(res.result) == 0 {
		return nil
	}
	if err := json.Unmarshal(res.result, result); err != nil {
		return &Error{Code: CodeTransport, Message: "decoding plugin result: " + err.Error()}
	}
	return nil
}

func (s *session) removePending(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.pending[id]; !ok {
		return false
	}
	delete(s.pending, id)
	return true
}

func (s *session) writeNotification(method string, params any) error {
	rawParams, err := marshalParams(params)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(rpcRequest{JSONRPC: "2.0", Method: method, Params: rawParams})
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = s.stdin.Write(raw)
	return err
}

func (s *session) kill() {
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	_ = s.stdin.Close()
	select {
	case <-s.reaped:
	case <-time.After(shutdownGrace):
	}
}

func (s *session) closeGraceful() {
	start := time.Now()
	if s.isAlive() {
		ctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
		_ = s.call(ctx, "shutdown", map[string]any{}, nil)
		cancel()
	}
	_ = s.stdin.Close()
	remaining := shutdownGrace - time.Since(start)
	if remaining > 0 {
		select {
		case <-s.reaped:
			return
		case <-time.After(remaining):
		}
	}
	s.kill()
}

type tailBuffer struct {
	mu   sync.Mutex
	max  int
	data []byte
}

func newTail(max int) *tailBuffer { return &tailBuffer{max: max} }

func (t *tailBuffer) Write(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	if len(t.data) > t.max {
		t.data = t.data[len(t.data)-t.max:]
	}
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.data)
}
