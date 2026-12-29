package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/rafaelvieiras/my-media-db/internal/plugin"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
)

// ProviderError is a provider failure reported across the plugin boundary (or
// synthesized by the host for transport and protocol faults). Code is stable
// and machine-readable; Message is human-readable.
type ProviderError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *ProviderError) Error() string {
	if e == nil {
		return "<nil provider error>"
	}
	if e.Code == "" {
		return e.Message
	}
	return fmt.Sprintf("plugin %s: %s", e.Code, e.Message)
}

// mapError translates plugin transport/protocol errors to the provider error
// vocabulary. The not-found code becomes provider.ErrNaoEncontrado so
// errors.Is still works; context errors are returned unchanged.
func mapError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	var pe *plugin.Error
	if errors.As(err, &pe) {
		switch pe.Code {
		case pluginwire.CodeNotFound:
			return provider.ErrNaoEncontrado
		case pluginwire.CodeProviderError:
			var data pluginwire.ProviderErrorData
			if uerr := json.Unmarshal(pe.Data, &data); uerr != nil || data.Code == "" {
				return &ProviderError{Code: "plugin_protocol", Message: "malformed provider error from plugin"}
			}
			return &ProviderError{Code: data.Code, Message: data.Message}
		case pluginwire.CodeProtocolMismatch:
			return &ProviderError{Code: "protocol_mismatch", Message: pe.Message}
		case pluginwire.CodeConfigError:
			return &ProviderError{Code: "config_error", Message: pe.Message}
		case plugin.CodeTransport:
			return &ProviderError{Code: "plugin_transport", Message: pe.Message}
		case plugin.CodeInternalError:
			return &ProviderError{Code: "plugin_error", Message: pe.Message}
		default:
			return &ProviderError{Code: "plugin_error", Message: pe.Message}
		}
	}
	if errors.Is(err, plugin.ErrClosed) {
		return &ProviderError{Code: "plugin_closed", Message: "plugin is closed"}
	}
	return &ProviderError{Code: "plugin_error", Message: err.Error()}
}
