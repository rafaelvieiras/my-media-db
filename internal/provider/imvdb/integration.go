package imvdb

import (
	"strings"

	"github.com/rafaelvieiras/my-media-db/internal/integration"
)

// descriptorIntegration is the plugin config schema for IMVDb. Since ADR-0063
// built-in plugins derive their manifest and config form from this descriptor.
type descriptorIntegration struct{}

// NovoDescriptorIntegracao creates the IMVDb integration descriptor.
func NovoDescriptorIntegracao() integration.Descriptor {
	return descriptorIntegration{}
}

// Slug is the stable URL/registry key and the provider source name.
func (descriptorIntegration) Slug() string { return "imvdb" }

// Nome is the friendly UI label.
func (descriptorIntegration) Nome() string { return "IMVDb" }

// Descricao is the supporting help text.
func (descriptorIntegration) Descricao() string {
	return "IMVDb — metadata and artwork for music videos (music video library type)."
}

// Campos describes the personal API key.
func (descriptorIntegration) Campos() []integration.Campo {
	return []integration.Campo{
		{
			Nome:        "api_key",
			Label:       "API key",
			Tipo:        integration.TipoSegredo,
			Obrigatorio: true,
			EnvVar:      "MYMEDIADB_IMVDB_API_KEY",
			Ajuda:       "App key from your IMVDb developer account. The API sends it in the IMVDB-APP-KEY header; without it search and detail stay disabled.",
			Placeholder: "IMVDb app key",
		},
	}
}

// Configurada reports whether a usable API key is present.
func (descriptorIntegration) Configurada(efetivos map[string]string) bool {
	return Credencial{APIKey: strings.TrimSpace(efetivos["api_key"])}.Configurada()
}
