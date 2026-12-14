package tvdb

import "github.com/rafaelvieiras/my-media-db/internal/integration"

// descriptorIntegracao implements integration.Descriptor for TheTVDB — the same pattern
// as internal/provider/tmdb.descriptorIntegracao (TMDB was the first consumer). It only
// describes the SCHEMA of the credential (a single field, the project API key) and
// delegates Configurada to the SAME rule Credencial.Configurada already uses, so the two
// can never disagree.
//
// Why it exists: until now the TVDB key came straight from os.Getenv at boot, which meant
// the Integrations screen could not see or override it — the owner had to edit the
// container environment and restart it to change a credential that the UI already
// documents for TMDB. With the Descriptor the value resolves database → env var, so the
// screen can override the env without touching the deployment (ADR-0023).
type descriptorIntegracao struct{}

// NovoDescriptorIntegracao creates TheTVDB integration.Descriptor. Registered in
// cmd/mymediadb/main.go through server.WithIntegrations.
func NovoDescriptorIntegracao() integration.Descriptor {
	return descriptorIntegracao{}
}

// Slug is the stable URL/registry key -- "tvdb".
func (descriptorIntegracao) Slug() string { return "tvdb" }

// Nome is the friendly label for the UI.
func (descriptorIntegracao) Nome() string { return "TheTVDB" }

// Descricao is the short supporting text for the UI.
func (descriptorIntegracao) Descricao() string {
	return "TheTVDB -- provider de busca/enriquecimento de séries, e fonte do tvdb_id que o fanart.tv usa para achar a arte de série."
}

// Campos describes the project API key — the only credential the login requires.
func (descriptorIntegracao) Campos() []integration.Campo {
	return []integration.Campo{
		{
			Nome:   "api_key",
			Label:  "API Key (projeto)",
			Tipo:   integration.TipoSegredo,
			EnvVar: "MYMEDIADB_TTDB_API_KEY",
			Ajuda:  "Chave do PROJETO cadastrado em thetvdb.com (Dashboard > API Keys). É ela que abre a sessão JWT; não é a 'user key' pessoal.",
		},
	}
}

// Configurada delegates to the SAME rule Credencial.Configurada uses today (a filled-in
// API key) -- reuse instead of duplication.
func (descriptorIntegracao) Configurada(efetivos map[string]string) bool {
	return Credencial{APIKey: efetivos["api_key"]}.Configurada()
}
