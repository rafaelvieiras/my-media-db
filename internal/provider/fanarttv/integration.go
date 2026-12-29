package fanarttv

import (
	"strings"

	"github.com/rafaelvieiras/my-media-db/internal/integration"
)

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

// NovoDescriptorIntegracao creates the fanart.tv descriptor. Since ADR-0063 the
// plugin manager derives the built-in fanart.tv plugin manifest and config
// schema from it; the legacy /api/v1/integrations registry no longer lists it.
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

// tipostPadrao is the default of the `tipos` field: the three types fanart.tv actually
// serves. Season and album are NOT here on purpose — they arrive inside the "tv" and
// "artista" answers (ADR-0057), so a separate request would only refetch the same payload.
var tiposPadrao = []string{"movie", "tv", "artista"}

// Campos describes the personal API key (the only credential the v3 API needs) and the
// set of entity types this provider may be asked about (ADR-0057) — the knob that keeps a
// 20k-item library from asking fanart.tv about things it does not serve.
func (descriptorIntegracao) Campos() []integration.Campo {
	return []integration.Campo{
		{
			Nome:   "api_key",
			Label:  "API Key (pessoal)",
			Tipo:   integration.TipoSegredo,
			EnvVar: "MYMEDIADB_FANARTTV_API_KEY",
			Ajuda:  "Chave pessoal do seu perfil em fanart.tv (Account Settings > Personal API key). Sem ela o inventário de artes extras fica vazio.",
		},
		{
			Nome:  "tipos",
			Label: "Tipos de item consultados",
			Tipo:  integration.TipoMulti,
			Ajuda: "Episódio e faixa não existem na API do fanart.tv; temporada e álbum vêm junto da série e do artista, sem requisição extra.",
			Opcoes: []integration.Opcao{
				{Valor: "movie", Label: "Filme"},
				{Valor: "tv", Label: "Série (traz temporada)"},
				{Valor: "artista", Label: "Artista (traz álbum)"},
			},
		},
	}
}

// TiposHabilitados resolves the `tipos` field into the set the client accepts. An absent
// or empty value means the documented default (movie, tv, artista): a fresh install that
// never opened the screen keeps working.
func TiposHabilitados(efetivos map[string]string) []string {
	bruto := efetivos["tipos"]
	if bruto == "" {
		return append([]string(nil), tiposPadrao...)
	}
	var out []string
	for _, parte := range strings.Split(bruto, ",") {
		if t := strings.TrimSpace(parte); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// TiposPadrao exposes the documented default (used by the tests and by the UI hint).
func TiposPadrao() []string { return append([]string(nil), tiposPadrao...) }

// Configurada delegates to the SAME rule Credencial.Configurada uses today (a filled-in
// API key) -- reuse instead of duplication.
func (descriptorIntegracao) Configurada(efetivos map[string]string) bool {
	return Credencial{APIKey: efetivos["api_key"]}.Configurada()
}
