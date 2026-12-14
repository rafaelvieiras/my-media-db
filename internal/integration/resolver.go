package integration

import (
	"context"
	"encoding/json"
	"os"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
)

// Resolver computes the EFFECTIVE value of a Campo (ADR-0023, precedence inverted by
// ADR-0056): the Campo's environment variable → database (table integration_config) →
// absent. It
// follows the SAME pattern as internal/curation.Servico: it holds the *db.DB and
// uses the READ pool (ADR-0010) — the Resolver never writes; the HTTP PUT writes
// directly via sqlcgen (internal/server/integrations.go), the same pattern as
// the rest of internal/server/settings.go.
//
// Efetivo/Valores do not return an error on purpose (the same signature the
// decision prescribes): a real read failure in the database (not merely "slug
// never written") degrades silently to the env var, instead of propagating — it
// reflects the principle of never blocking the whole integration because of an
// optional read (AGENTS.md §6). The zero-value (*Resolver)(nil) is also safe:
// Efetivo degrades straight to the env var when there is no database (e.g.:
// route tests with no injected database).
type Resolver struct {
	database *db.DB
}

// NovoResolver creates the Resolver from the database pool.
func NovoResolver(database *db.DB) *Resolver {
	return &Resolver{database: database}
}

func (r *Resolver) leitura() *sqlcgen.Queries { return sqlcgen.New(r.database.Read) }

// Situacao is the resolution of ONE field with BOTH sides reported: the effective
// value and the raw state of each source (ADR-0056). The screen needs the two flags to
// warn that the value saved in the database is being IGNORED because the deployment
// defines the environment variable ("SobrescritoPeloAmbiente") — silence there is what
// made an operator edit a key in the UI and never understand why nothing changed.
type Situacao struct {
	// Valor is the effective value ("" when nothing is defined).
	Valor string
	// Origem is where Valor came from: "env", "banco" or "nenhum".
	Origem string
	// BancoDefinido tells whether integration_config holds a non-empty value.
	BancoDefinido bool
	// EnvDefinido tells whether the field's environment variable is set.
	EnvDefinido bool
}

// Definido reports whether the field has an effective value from any source.
func (s Situacao) Definido() bool { return s.Origem != "nenhum" }

// SobrescritoPeloAmbiente reports that BOTH sources define the field and the
// environment wins — the value saved in the database is dead weight.
func (s Situacao) SobrescritoPeloAmbiente() bool { return s.EnvDefinido && s.BancoDefinido }

// Situacao resolves ONE field of ONE integration reporting both sides. Precedence is
// ENVIRONMENT FIRST, database second (ADR-0056, superseding ADR-0023 on this point):
// the deployment is the machine's truth, and the database value is the convenience for
// whoever does not want to touch the container (or has no environment at all, e.g. a
// local run). A real read failure in the database degrades silently (never blocks the
// integration because of an optional read, AGENTS.md §6); the zero-value
// (*Resolver)(nil) is safe and resolves straight to the environment.
func (r *Resolver) Situacao(ctx context.Context, slug string, campo Campo) Situacao {
	s := Situacao{Origem: "nenhum"}
	if campo.EnvVar != "" {
		s.Valor = os.Getenv(campo.EnvVar)
		s.EnvDefinido = s.Valor != ""
	}
	if r != nil && r.database != nil {
		if v, achou := r.doBanco(ctx, slug, campo.Nome); achou && v != "" {
			s.BancoDefinido = true
			if !s.EnvDefinido {
				s.Valor = v
			}
		}
	}
	switch {
	case s.EnvDefinido:
		s.Origem = "env"
	case s.BancoDefinido:
		s.Origem = "banco"
	}
	return s
}

// Efetivo computes the effective value of ONE field of ONE integration through
// Situacao (environment first, database second). ok=false when neither source has it.
func (r *Resolver) Efetivo(ctx context.Context, slug string, campo Campo) (valor, origem string, ok bool) {
	s := r.Situacao(ctx, slug, campo)
	return s.Valor, s.Origem, s.Definido()
}

// doBanco reads integration_config and returns the stored value of the `nome`
// field, if present. Any read error (missing row, corrupted JSON) is treated as
// "not found in the database" — the caller falls back to the env var and never
// propagates an error (see the Resolver comment).
func (r *Resolver) doBanco(ctx context.Context, slug, nome string) (string, bool) {
	row, err := r.leitura().ObterIntegrationConfig(ctx, slug)
	if err != nil {
		return "", false
	}
	if row.ValuesJson == "" {
		return "", false
	}
	var valores map[string]string
	if err := json.Unmarshal([]byte(row.ValuesJson), &valores); err != nil {
		return "", false
	}
	v, existe := valores[nome]
	if !existe {
		return "", false
	}
	return v, true
}

// Valores aggregates Efetivo for ALL fields of a Descriptor at once — the format
// consumed by Descriptor.Configurada. Fields with no effective value (ok=false)
// stay out of the map.
func (r *Resolver) Valores(ctx context.Context, slug string, campos []Campo) map[string]string {
	out := make(map[string]string, len(campos))
	for _, c := range campos {
		if v, _, ok := r.Efetivo(ctx, slug, c); ok {
			out[c.Nome] = v
		}
	}
	return out
}
