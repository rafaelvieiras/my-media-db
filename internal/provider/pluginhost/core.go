package pluginhost

import (
	"context"
	"crypto/sha256"
	"encoding/json"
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

	cfgMu      sync.Mutex // guards the applied digest and config supplier calls
	applied    [32]byte
	hasApplied bool
	cfgCallMu  sync.Mutex // serializes configure requests across goroutines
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
	raw, err := c.desiredConfig()
	if err != nil {
		c.cfgMu.Unlock()
		return err
	}
	digest := sha256.Sum256(raw)
	c.cfgMu.Unlock()
	var res struct{}
	if err := call(ctx, pluginwire.MethodConfigure, pluginwire.ConfigureParams{Config: raw}, &res); err != nil {
		return err
	}
	c.cfgMu.Lock()
	c.applied = digest
	c.hasApplied = true
	c.cfgMu.Unlock()
	return nil
}

// syncConfig compares the digest of the current effective config with the
// last applied one and pushes configure when they differ.
func (c *core) syncConfig(ctx context.Context) error {
	c.cfgMu.Lock()
	raw, err := c.desiredConfig()
	if err != nil {
		c.cfgMu.Unlock()
		return err
	}
	digest := sha256.Sum256(raw)
	if c.hasApplied && c.applied == digest {
		c.cfgMu.Unlock()
		return nil
	}
	c.cfgMu.Unlock()

	c.cfgCallMu.Lock()
	defer c.cfgCallMu.Unlock()
	c.cfgMu.Lock()
	raw, err = c.desiredConfig()
	if err != nil {
		c.cfgMu.Unlock()
		return err
	}
	digest = sha256.Sum256(raw)
	if c.hasApplied && c.applied == digest {
		c.cfgMu.Unlock()
		return nil
	}
	c.cfgMu.Unlock()
	var res struct{}
	if err := c.client.Call(ctx, pluginwire.MethodConfigure, pluginwire.ConfigureParams{Config: raw}, &res); err != nil {
		return err
	}
	c.cfgMu.Lock()
	c.applied = digest
	c.hasApplied = true
	c.cfgMu.Unlock()
	return nil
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
