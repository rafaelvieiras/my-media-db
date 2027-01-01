// Package pluginhost adapts a metadata provider plugin subprocess to the
// provider contract of internal/provider. The child speaks the JSON-RPC 2.0
// stdio protocol version 1 documented in internal/plugin and
// internal/provider/pluginwire.
//
// Capabilities are fixed at the initialize handshake. The plugin replies with
// its manifest {name, version, protocol, capabilities}; Open returns a Host
// whose dynamic type implements provider.Provider plus only the optional
// capability interfaces the manifest declares (ColecaoProvider,
// TituloAlternativoProvider, SerieProvider, SerieRicoProvider,
// TvdbCruzadoProvider, SimilarProvider, PessoaProvider, ResolvedorDeID,
// ArteProvider, ArteProviderAtivo, provider.EntityTypeProvider and
// librarytype.Provider). A plugin that advertises only the core
// provider does not satisfy any optional type assertion. Host also exposes the
// process controls Info, Capabilities, Status, Restart and Close.
//
// Configuration timing. The host never passes secrets in argv or logs. It
// receives a config supplier (a closure, like the live credential of
// ADR-0056) and sends the effective configuration as a configure request right
// after initialize, before any functional call, and again whenever the digest
// of the supplied JSON changes. A credential saved in the UI therefore applies
// without restarting the child; configure errors surface as config_error. The
// initial configuration is validated during Open, so a plugin that rejects it
// fails startup.
//
// Error mapping. Wire -32001 maps to provider.ErrNaoEncontrado, so
// errors.Is(err, provider.ErrNaoEncontrado) works across the process boundary.
// Wire -32002 carries {code,message} and maps to *ProviderError. Protocol
// mismatches, rejected configuration, transport failures, a closed host and
// plugin internal errors map to *ProviderError with stable codes
// (protocol_mismatch, config_error, plugin_transport, plugin_closed,
// plugin_error). Caller context cancellation and deadlines are returned
// unchanged, so errors.Is(err, context.Canceled/DeadlineExceeded) works.
//
// Supervision. The child starts on demand, a crash fails only in-flight
// calls, and the next call restarts it after the bounded backoff implemented
// by internal/plugin. Status reports the process state, restart count, last
// error, start time and manifest; Restart replaces the child immediately;
// Close sends shutdown and reaps the process.
package pluginhost

//go:generate go run gen_facade.go

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
)

const defaultCallTimeout = 15 * time.Second

// Options configures one provider plugin subprocess. Path is required and is
// executed directly with Args, never through a shell. Config is the live
// configuration supplier: it is called on each operation and whenever a
// digest change must be checked; return nil or empty for "no configuration".
// Secrets belong in Config, never in Args.
type Options struct {
	Path           string
	Args           []string
	Env            []string
	Stderr         io.Writer
	Config         func() json.RawMessage
	InitTimeout    time.Duration
	RestartBackoff time.Duration
	// CallTimeout bounds the pure provider methods that do not receive a
	// context (MapearDetalhe, Similares, TvdbIDDoDetalheSerie). Default 15s.
	CallTimeout time.Duration
}

// Host is the capability-limited provider returned by Open plus the controls
// over its child process. The dynamic type satisfies provider.Provider and
// exactly the optional provider capabilities advertised in the plugin's
// initialize manifest.
type Host interface {
	provider.Provider
	// Info returns the manifest from the most recent successful initialize.
	Info() plugin.Info
	// Capabilities returns the optional capability names advertised at
	// handshake.
	Capabilities() []string
	// Status reports the live process state.
	Status() plugin.Status
	// Restart replaces the child immediately and re-applies the current
	// configuration. Capabilities stay fixed at the original handshake.
	Restart(ctx context.Context) error
	// Close sends shutdown and reaps the child. It is idempotent.
	Close() error
}

// controller holds the runtime shared by every generated facade.
type controller struct {
	rt   *core
	mask uint16
}

func (c *controller) Info() plugin.Info {
	return c.rt.client.Info()
}

func (c *controller) Capabilities() []string {
	out := make([]string, 0, len(capabilityTable))
	for _, cap := range capabilityTable {
		if c.mask&(1<<cap.bit) != 0 {
			out = append(out, cap.name)
		}
	}
	return out
}

func (c *controller) Status() plugin.Status {
	return c.rt.client.Status()
}

func (c *controller) Restart(ctx context.Context) error {
	if err := c.rt.client.Restart(ctx); err != nil {
		return mapError(err)
	}
	return nil
}

func (c *controller) Close() error {
	return c.rt.client.Close()
}

// Open starts the plugin, performs the initialize handshake and the initial
// configure request, then builds the capability-limited Host.
func Open(ctx context.Context, opts Options) (Host, error) {
	if opts.Path == "" {
		return nil, errors.New("pluginhost: Path is required")
	}
	callTimeout := opts.CallTimeout
	if callTimeout <= 0 {
		callTimeout = defaultCallTimeout
	}
	rt := &core{cfg: opts.Config, callTimeout: callTimeout}
	client, err := plugin.NewClient(plugin.ClientConfig{
		Path:           opts.Path,
		Args:           opts.Args,
		Env:            opts.Env,
		Stderr:         opts.Stderr,
		InitTimeout:    opts.InitTimeout,
		RestartBackoff: opts.RestartBackoff,
		OnStart:        rt.onStart,
	})
	if err != nil {
		return nil, err
	}
	rt.client = client
	if err := client.EnsureStarted(ctx); err != nil {
		_ = client.Close()
		return nil, mapError(err)
	}
	info := client.Info()
	name := info.Name
	if name == "" {
		name = filepath.Base(opts.Path)
	}
	rt.name = name
	mask := capabilityMask(info.Capabilities)
	ctl := &controller{rt: rt, mask: mask}
	return newFacade(mask, ctl, adaptersFor(rt)), nil
}
