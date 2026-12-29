// Command fixture is the test plugin for internal/plugin. It speaks the
// generic JSON-RPC stdio protocol through plugin.Serve and exposes canned
// methods used by the tests.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/plugin"
)

func main() {
	if d := os.Getenv("FIXTURE_INIT_DELAY_MS"); d != "" {
		ms, _ := strconv.Atoi(d)
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
	var (
		mu     sync.Mutex
		config json.RawMessage
	)
	err := plugin.Serve(context.Background(), plugin.ServeConfig{
		Name:         "fixture",
		Version:      "1",
		Capabilities: []string{"demo"},
		OnConfigure: func(_ context.Context, raw json.RawMessage) error {
			if strings.Contains(string(raw), `"reject":true`) {
				return errors.New("configuration rejected by fixture")
			}
			mu.Lock()
			config = append(json.RawMessage(nil), raw...)
			mu.Unlock()
			return nil
		},
		Handler: plugin.HandlerFunc(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			switch method {
			case "echo":
				var p struct {
					Value string `json:"value"`
					N     int    `json:"n"`
				}
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				return map[string]any{"value": p.Value, "n": p.N}, nil
			case "pid":
				return os.Getpid(), nil
			case "config":
				mu.Lock()
				raw := append(json.RawMessage(nil), config...)
				mu.Unlock()
				return raw, nil
			case "slow":
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(5 * time.Second):
					return "late", nil
				}
			case "crash":
				os.Exit(3)
				return nil, nil
			case "failwithlog":
				fmt.Fprintln(os.Stderr, "boom-line")
				time.Sleep(50 * time.Millisecond)
				os.Exit(2)
				return nil, nil
			case "stderr":
				fmt.Fprintln(os.Stderr, "fixture-log-line")
				return "ok", nil
			case "malformed":
				_, _ = os.Stdout.WriteString("{not json\n")
				<-ctx.Done()
				return nil, ctx.Err()
			case "big":
				return strings.Repeat("x", 4096), nil
			case "badresult":
				return make(chan int), nil
			case "fail":
				return nil, &plugin.Error{
					Code:    -32001,
					Message: "fixture miss",
					Data:    json.RawMessage(`{"detail":"x"}`),
				}
			case "plainfail":
				return nil, errors.New("plain failure")
			case "nilresult":
				return nil, nil
			default:
				return nil, &plugin.Error{Code: plugin.CodeMethodNotFound, Message: "unknown method " + method}
			}
		}),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "fixture:", err)
		os.Exit(1)
	}
}
