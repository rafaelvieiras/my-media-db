package plugin

import (
	"encoding/json"
	"errors"
)

// ProtocolVersion is the stdio JSON-RPC protocol version carried by the
// initialize request and echoed by the plugin in its reply.
const ProtocolVersion = 1

// JSON-RPC and application error codes. The standard range covers protocol
// faults; CodeIncompatibleProtocol and CodeConfigError are handshake errors
// shared by every plugin; CodeTransport is synthesized by the host client
// when the child dies, its pipe breaks or its output cannot be decoded.
const (
	CodeParseError           = -32700
	CodeInvalidRequest       = -32600
	CodeMethodNotFound       = -32601
	CodeInvalidParams        = -32602
	CodeInternalError        = -32603
	CodeIncompatibleProtocol = -32010
	CodeConfigError          = -32011
	CodeTransport            = -32090
)

// ErrClosed is returned by Client calls after Close has run.
var ErrClosed = errors.New("plugin: client closed")

// Error is a JSON-RPC error object. The plugin SDK maps a plain handler error
// to CodeInternalError; a handler returns *Error to pick a specific code and
// optional Data. Callers inspect it with errors.As.
type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil plugin error>"
	}
	if e.Message != "" {
		return e.Message
	}
	return "plugin error"
}
