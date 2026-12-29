package pluginhost

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
)

// core is the process-backed runtime shared by every capability adapter. It
// owns the plugin client, the provider name and the config digest tracking.
type core struct {
	client      *plugin.Client
	name        string
	cfg         func() json.RawMessage
	callTimeout time.Duration

	// cfgMu serializes taking a config snapshot, pushing configure and
	// updating applied, in both onStart (fresh session under the client's
	// startMu) and syncConfig. Lock order is always startMu -> cfgMu;
	// syncConfig releases cfgMu before EnsureStarted and uses CallCurrent so it
	// never waits on startMu while holding cfgMu.
	cfgMu      sync.Mutex
	applied    [32]byte
	hasApplied bool
}

// desiredConfig returns the current effective config as JSON, normalizing
// empty to {} and rejecting invalid JSON from the supplier.
func (c *core) desiredConfig() (json.RawMessage, error) {
	if c.cfg == nil {
		return json.RawMessage("{}"), nil
	}
	raw := c.cfg()
	if len(raw) == 0 {
		return json.RawMessage("{}"), nil
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("pluginhost: config supplier returned invalid JSON")
	}
	return raw, nil
}

// onStart pushes the effective configuration right after every initialize
// (start, crash restart and explicit Restart), before any other call reaches
// the fresh child.
func (c *core) onStart(ctx context.Context, call plugin.CallFunc) error {
	c.cfgMu.Lock()
	defer c.cfgMu.Unlock()
	raw, err := c.desiredConfig()
	if err != nil {
		return err
	}
	digest := sha256.Sum256(raw)
	var res struct{}
	if err := call(ctx, pluginwire.MethodConfigure, pluginwire.ConfigureParams{Config: raw}, &res); err != nil {
		return err
	}
	c.applied = digest
	c.hasApplied = true
	return nil
}

// syncConfig compares the digest of the current effective config with the
// last applied one and pushes configure when they differ. The push is
// serialized by cfgMu and targets the current session through CallCurrent,
// never a stale snapshot captured before a concurrent restart. After each
// successful push the supplier is re-read while cfgMu is still held, so the
// last observed configuration wins even if it changed in flight.
func (c *core) syncConfig(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.client.EnsureStarted(ctx); err != nil {
			return err
		}
		retry, err := c.syncConfigCurrent(ctx)
		if err != nil {
			return err
		}
		if !retry {
			return nil
		}
	}
}

// syncConfigCurrent performs one serialized snapshot/push cycle on the live
// session. It reports retry=true when a concurrent Restart replaced the
// session before configure could be sent; the caller then waits for the new
// session (and its onStart configure) and re-checks the digest.
func (c *core) syncConfigCurrent(ctx context.Context) (retry bool, err error) {
	c.cfgMu.Lock()
	defer c.cfgMu.Unlock()
	for {
		raw, err := c.desiredConfig()
		if err != nil {
			return false, err
		}
		digest := sha256.Sum256(raw)
		if c.hasApplied && c.applied == digest {
			return false, nil
		}
		var res struct{}
		err = c.client.CallCurrent(ctx, pluginwire.MethodConfigure, pluginwire.ConfigureParams{Config: raw}, &res)
		if errors.Is(err, plugin.ErrNoSession) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		c.applied = digest
		c.hasApplied = true
	}
}

// call pushes a changed configuration (if any) and then sends one request.
func (c *core) call(ctx context.Context, method string, params, result any) error {
	if err := c.syncConfig(ctx); err != nil {
		return mapError(err)
	}
	if err := c.client.Call(ctx, method, params, result); err != nil {
		return mapError(err)
	}
	return nil
}

// pureContext bounds provider methods that have no caller context.
func (c *core) pureContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), c.callTimeout)
}
