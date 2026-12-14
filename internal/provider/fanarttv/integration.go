package fanarttv

import "github.com/rafaelvieiras/my-media-db/internal/integration"

// descriptorIntegracao implements integration.Descriptor for fanart.tv — the same pattern
// as internal/provider/tmdb.descriptorIntegracao. fanart.tv is the ONLY source of the
// EXTRA artwork kinds (logo, clearart, disc, banner, thumb, character art): TMDB/TVDB do
// not publish them. Without a key the provider is registered but answers nothing, so the
// whole catalog ends up with poster + background only — exactly what production showed
// (4 488 posters, 1 553 backgrounds, zero logo/clearart/disc/banner/thumb).
//
// The key came straight from os.Getenv at boot until now: the Integrations screen could
// not see it, so the owner had to edit the container environment for a credential the UI
// already documents for TMDB. With the Descriptor the value resolves database → env var
// (ADR-0023).
type descriptorIntegracao struct{}

// NovoDescriptorIntegracao creates the fanart.tv integration.Descriptor. Registered in
// cmd/mymediadb/main.go through server.WithIntegrations.
func NovoDescriptorIntegracao() integration.Descriptor {
	return descriptorIntegracao{}
}

// Slug is the stable URL/registry key -- "fanarttv" (also the source of the artwork
// inventory rows in media_external).
func (descriptorIntegracao) Slug() string { return "fanarttv" }

// Nome is the friendly label for the UI.
func (descriptorIntegracao) Nome() string { return "fanart.tv" }

// Descricao is the short supporting text for the UI.
func (descriptorIntegracao) Descricao() string {
	return "fanart.tv -- fonte exclusiva das artes EXTRAS (logo, clearart, disco, banner, thumb, arte de personagem) que TMDB e TheTVDB não publicam."
}

// Campos describes the personal API key — the only credential the v3 API needs.
func (descriptorIntegracao) Campos() []integration.Campo {
	return []integration.Campo{
		{
			Nome:   "api_key",
			Label:  "API Key (pessoal)",
			Tipo:   integration.TipoSegredo,
			EnvVar: "MYMEDIADB_FANARTTV_API_KEY",
			Ajuda:  "Chave pessoal do seu perfil em fanart.tv (Account Settings > Personal API key). Sem ela o inventário de artes extras fica vazio.",
		},
	}
}

// Configurada delegates to the SAME rule Credencial.Configurada uses today (a filled-in
// API key) -- reuse instead of duplication.
func (descriptorIntegracao) Configurada(efetivos map[string]string) bool {
	return Credencial{APIKey: efetivos["api_key"]}.Configurada()
}
