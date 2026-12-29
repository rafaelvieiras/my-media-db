package plugin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

const shutdownHandlerGrace = time.Second

// Handler answers protocol methods other than initialize and shutdown.
// params and the returned value are encoded as JSON. Returning *Error chooses
// the JSON-RPC error code; any other error becomes CodeInternalError.
type Handler interface {
	Handle(ctx context.Context, method string, params json.RawMessage) (any, error)
}

// HandlerFunc adapts a function to Handler.
type HandlerFunc func(ctx context.Context, method string, params json.RawMessage) (any, error)

// Handle implements Handler.
func (f HandlerFunc) Handle(ctx context.Context, method string, params json.RawMessage) (any, error) {
	return f(ctx, method, params)
}

// ServeConfig describes the plugin side. Serve answers initialize and
// shutdown itself, calls OnConfigure for configure requests and forwards every
// other method to Handler. Stdin and Stdout default to os.Stdin and os.Stdout,
// which also allows tests over pipes.
type ServeConfig struct {
	Name            string
	Version         string
	Protocol        int
	Capabilities    []string
	OnConfigure     func(ctx context.Context, config json.RawMessage) error
	Handler         Handler
	Stdin           io.Reader
	Stdout          io.Writer
	MaxMessageBytes int
}

type initializeParams struct {
	Protocol int `json:"protocol"`
}

type configureParams struct {
	Config json.RawMessage `json:"config"`
}

type readEvent struct {
	line []byte
	err  error
}

// Serve runs the plugin protocol on stdin/stdout until context cancellation,
// stdin EOF or a shutdown request. It returns nil on a clean stop; a handler
// error is answered as a JSON-RPC error and does not stop Serve.
func Serve(ctx context.Context, cfg ServeConfig) error {
	if cfg.Handler == nil {
		return errors.New("plugin: ServeConfig.Handler is required")
	}
	if cfg.Protocol == 0 {
		cfg.Protocol = ProtocolVersion
	}
	if cfg.Stdin == nil {
		cfg.Stdin = os.Stdin
	}
	if cfg.Stdout == nil {
		cfg.Stdout = os.Stdout
	}
	maxBytes := cfg.MaxMessageBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxMessageBytes
	}
	info := Info{
		Name:         cfg.Name,
		Version:      cfg.Version,
		Protocol:     cfg.Protocol,
		Capabilities: cfg.Capabilities,
	}

	var writeMu sync.Mutex
	send := func(resp rpcResponse) {
		_ = writeMessage(cfg.Stdout, &writeMu, resp)
	}
	sendResult := func(id int64, result any) {
		raw, err := marshalResult(result)
		if err != nil {
			send(rpcResponse{
				JSONRPC: "2.0",
				ID:      formatID(id),
				Error:   &Error{Code: CodeInternalError, Message: "encoding result: " + err.Error()},
			})
			return
		}
		send(rpcResponse{JSONRPC: "2.0", ID: formatID(id), Result: raw})
	}
	sendError := func(idRaw json.RawMessage, err error) {
		var pe *Error
		if !errors.As(err, &pe) || pe == nil {
			pe = &Error{Code: CodeInternalError, Message: err.Error()}
		}
		send(rpcResponse{JSONRPC: "2.0", ID: idRaw, Error: pe})
	}

	serveCtx, cancelServe := context.WithCancel(ctx)
	defer cancelServe()

	var (
		stateMu     sync.Mutex
		initialized bool
		configured  bool
		cancels     = map[int64]context.CancelFunc{}
		wg          sync.WaitGroup
	)
	cancelAll := func() {
		stateMu.Lock()
		fns := make([]context.CancelFunc, 0, len(cancels))
		for _, cancel := range cancels {
			fns = append(fns, cancel)
		}
		stateMu.Unlock()
		for _, cancel := range fns {
			cancel()
		}
	}
	stopServers := func() {
		cancelAll()
		done := make(chan struct{})
		go func() {
			wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(shutdownHandlerGrace):
		}
	}

	events := make(chan readEvent)
	go func() {
		defer close(events)
		br := bufio.NewReader(cfg.Stdin)
		for {
			line, err := readLine(br, maxBytes)
			if errors.Is(err, errLineTooLong) {
				select {
				case events <- readEvent{err: err}:
				case <-serveCtx.Done():
					return
				}
				continue
			}
			if err != nil {
				select {
				case events <- readEvent{err: err}:
				case <-serveCtx.Done():
				}
				return
			}
			select {
			case events <- readEvent{line: line}:
			case <-serveCtx.Done():
				return
			}
		}
	}()

	for {
		select {
		case <-serveCtx.Done():
			stopServers()
			return serveCtx.Err()
		case ev, ok := <-events:
			if !ok {
				stopServers()
				return nil
			}
			if ev.err != nil {
				switch {
				case errors.Is(ev.err, errLineTooLong):
					sendError(json.RawMessage("null"), &Error{Code: CodeParseError, Message: "request exceeds size limit"})
					continue
				case errors.Is(ev.err, io.EOF):
					stopServers()
					return nil
				default:
					stopServers()
					return fmt.Errorf("plugin: reading request: %w", ev.err)
				}
			}
			trimmed := strings.TrimSpace(string(ev.line))
			if trimmed == "" {
				continue
			}
			line := []byte(trimmed)
			if !json.Valid(line) {
				sendError(json.RawMessage("null"), &Error{Code: CodeParseError, Message: "invalid JSON"})
				continue
			}
			var req rpcRequest
			if err := json.Unmarshal(line, &req); err != nil {
				sendError(json.RawMessage("null"), &Error{Code: CodeInvalidRequest, Message: err.Error()})
				continue
			}
			idRaw := json.RawMessage("null")
			if req.ID != nil {
				idRaw = formatID(*req.ID)
			}
			if req.JSONRPC != "2.0" || req.Method == "" {
				sendError(idRaw, &Error{Code: CodeInvalidRequest, Message: "invalid JSON-RPC request"})
				continue
			}

			switch req.Method {
			case "initialize":
				if req.ID == nil {
					continue
				}
				stateMu.Lock()
				already := initialized
				stateMu.Unlock()
				if already {
					sendError(idRaw, &Error{Code: CodeInvalidRequest, Message: "plugin already initialized"})
					continue
				}
				var p initializeParams
				if len(req.Params) > 0 {
					if err := json.Unmarshal(req.Params, &p); err != nil {
						sendError(idRaw, &Error{Code: CodeInvalidParams, Message: err.Error()})
						continue
					}
				}
				if p.Protocol != cfg.Protocol {
					sendError(idRaw, &Error{
						Code:    CodeIncompatibleProtocol,
						Message: fmt.Sprintf("unsupported protocol %d (want %d)", p.Protocol, cfg.Protocol),
					})
					continue
				}
				stateMu.Lock()
				initialized = true
				stateMu.Unlock()
				sendResult(*req.ID, info)

			case "configure":
				stateMu.Lock()
				ready := initialized
				stateMu.Unlock()
				if !ready {
					if req.ID != nil {
						sendError(idRaw, &Error{Code: CodeInvalidRequest, Message: "plugin not initialized"})
					}
					continue
				}
				var p configureParams
				if err := json.Unmarshal(req.Params, &p); err != nil {
					if req.ID != nil {
						sendError(idRaw, &Error{Code: CodeInvalidParams, Message: err.Error()})
					}
					continue
				}
				if cfg.OnConfigure != nil {
					if err := cfg.OnConfigure(serveCtx, p.Config); err != nil {
						var pe *Error
						if !errors.As(err, &pe) || pe == nil {
							pe = &Error{Code: CodeConfigError, Message: err.Error()}
						}
						if req.ID != nil {
							sendError(idRaw, pe)
						}
						continue
					}
				}
				stateMu.Lock()
				configured = true
				stateMu.Unlock()
				if req.ID != nil {
					sendResult(*req.ID, map[string]any{})
				}

			case "cancel":
				var p cancelParams
				if err := json.Unmarshal(req.Params, &p); err != nil {
					continue
				}
				stateMu.Lock()
				cancel := cancels[p.ID]
				stateMu.Unlock()
				if cancel != nil {
					cancel()
				}

			case "shutdown":
				stopServers()
				if req.ID != nil {
					sendResult(*req.ID, map[string]any{})
				}
				return nil

			default:
				if req.ID == nil {
					continue
				}
				stateMu.Lock()
				ready := initialized
				needsConfig := cfg.OnConfigure != nil && !configured
				stateMu.Unlock()
				if !ready {
					sendError(idRaw, &Error{Code: CodeInvalidRequest, Message: "plugin not initialized"})
					continue
				}
				if needsConfig {
					sendError(idRaw, &Error{Code: CodeConfigError, Message: "plugin not configured"})
					continue
				}
				id := *req.ID
				reqCtx, cancel := context.WithCancel(serveCtx)
				stateMu.Lock()
				cancels[id] = cancel
				stateMu.Unlock()
				wg.Add(1)
				go func(method string, params json.RawMessage) {
					defer wg.Done()
					defer cancel()
					result, err := cfg.Handler.Handle(reqCtx, method, params)
					stateMu.Lock()
					delete(cancels, id)
					stateMu.Unlock()
					if err != nil {
						sendError(formatID(id), err)
						return
					}
					sendResult(id, result)
				}(req.Method, req.Params)
			}
		}
	}
}

// marshalResult encodes a handler result; nil becomes JSON null.
func marshalResult(result any) (json.RawMessage, error) {
	if result == nil {
		return json.RawMessage("null"), nil
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return raw, nil
}
