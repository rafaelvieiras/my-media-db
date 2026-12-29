// Command raw is a minimal JSON-RPC stdio helper for tests that need control
// over stdin reading and process exit timing, which plugin.Serve deliberately
// hides. It answers initialize/configure so plugin.Client can start it, then
// exposes methods with hostile behaviour.
package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"time"
)

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func reply(id int64, result any) {
	raw, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
	if err != nil {
		os.Exit(2)
	}
	_, _ = os.Stdout.Write(append(raw, '\n'))
}

func main() {
	br := bufio.NewReaderSize(os.Stdin, 64*1024)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				return
			}
			return
		}
		var req request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			if req.ID != nil {
				reply(*req.ID, map[string]any{
					"name":     "raw",
					"version":  "1",
					"protocol": 1,
				})
			}
		case "configure":
			if req.ID != nil {
				reply(*req.ID, map[string]any{})
			}
		case "stallread":
			if req.ID != nil {
				reply(*req.ID, map[string]any{"ok": true})
			}
			// Stop reading stdin forever without tripping Go's deadlock
			// detector. The host's pipe fills on the next request and its
			// writes stay blocked until the host closes stdin or kills us.
			time.Sleep(24 * time.Hour)
		case "replythenexit":
			if req.ID != nil {
				reply(*req.ID, map[string]any{"value": "bye"})
			}
			os.Exit(0)
		default:
			if req.ID != nil {
				reply(*req.ID, map[string]any{"method": req.Method, "ok": true})
			}
		}
	}
}
