package plugin

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
)

// defaultMaxMessageBytes bounds one JSON-RPC line in both directions. A
// message larger than this is rejected instead of being buffered without
// limit.
const defaultMaxMessageBytes = 16 << 20

var errLineTooLong = errors.New("plugin: message exceeds size limit")

// rpcRequest is a request or notification sent over the wire. ID is nil for
// notifications (cancel).
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// rpcResponse is a response sent by the plugin. ID is raw so a parse error
// can answer with a JSON null id.
type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// rpcResponseIn is how the host client decodes a response: the id is always a
// number for the responses it cares about.
type rpcResponseIn struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *Error          `json:"error"`
}

type cancelParams struct {
	ID int64 `json:"id"`
}

// readLine reads one newline-terminated message, bounding the total size. An
// oversized line is drained up to its newline so the stream stays aligned and
// errLineTooLong is returned.
func readLine(r *bufio.Reader, max int) ([]byte, error) {
	if max <= 0 {
		max = defaultMaxMessageBytes
	}
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > max {
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = r.ReadSlice('\n')
			}
			return nil, errLineTooLong
		}
		if err == nil {
			return line, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(line) > 0 {
			return line, nil
		}
		return nil, err
	}
}

// writeMessage encodes v as one JSON line and writes it under mu.
func writeMessage(w io.Writer, mu *sync.Mutex, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	mu.Lock()
	defer mu.Unlock()
	_, err = w.Write(raw)
	return err
}

// formatID renders a numeric JSON-RPC id.
func formatID(id int64) json.RawMessage {
	return json.RawMessage(strconv.FormatInt(id, 10))
}

// marshalParams encodes request params, treating nil as absent.
func marshalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("plugin: encoding params: %w", err)
	}
	return raw, nil
}
