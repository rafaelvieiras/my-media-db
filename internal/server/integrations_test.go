package server

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/integration"
)

// fakeIntegrationDescritor is a minimal integration.Descriptor to exercise
// the generic API without depending on the real tmdb. Two fields:
// "token" (secret, with a fallback env var) and "modo" (text, without an env var —
// it can only come from the database), covering the two branches of `valor` in the JSON
// (never for a secret; present for a non-secret when there is an effective value).
type fakeIntegrationDescritor struct{}

func (fakeIntegrationDescritor) Slug() string      { return "fake" }
func (fakeIntegrationDescritor) Nome() string      { return "Fake" }
func (fakeIntegrationDescritor) Descricao() string { return "Integração fake para teste." }
func (fakeIntegrationDescritor) Campos() []integration.Campo {
	return []integration.Campo{
		{Nome: "token", Label: "Token", Tipo: integration.TipoSegredo, EnvVar: "MYMEDIADB_TESTE_FAKE_TOKEN"},
		{Nome: "modo", Label: "Modo", Tipo: integration.TipoTexto},
	}
}
func (fakeIntegrationDescritor) Configurada(efetivos map[string]string) bool {
	return efetivos["token"] != ""
}

// setupIntegrationsServer starts a Server with a temporary migrated database and the
// fakeIntegrationDescritor already registered under the slug "fake".
func setupIntegrationsServer(t *testing.T) (http.Handler, *db.DB) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "integrations.sqlite")
	database, err := db.Open(db.Config{Path: dbPath})
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	h, err := New("v-teste", database, WithIntegrations(fakeIntegrationDescritor{})).Handler()
	if err != nil {
		t.Fatalf("Handler: %v", err)
	}
	return h, database
}

// campoPorNome finds an item of `campos` (decoded as []any of
// map[string]any) by `nome` — used to inspect the EXACT presence/absence
// of the `valor` key in the raw JSON (integrationCampoDTO.Valor is omitempty).
func campoPorNome(t *testing.T, corpo map[string]any, nome string) map[string]any {
	t.Helper()
	campos, ok := corpo["campos"].([]any)
	if !ok {
		t.Fatalf("corpo.campos não é array: %v", corpo)
	}
	for _, c := range campos {
		m, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if m["nome"] == nome {
			return m
		}
	}
	t.Fatalf("campo %q não encontrado em %v", nome, campos)
	return nil
}

// bufferDeBytes is satisfied by *bytes.Buffer (httptest.ResponseRecorder.Body).
type bufferDeBytes interface{ Bytes() []byte }

func decodeMap(t *testing.T, buf bufferDeBytes) map[string]any {
	t.Helper()
	var out map[string]any
	body := buf.Bytes()
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decodificar JSON: %v (corpo=%s)", err, body)
	}
	return out
}

// TestListIntegrationsConfiguradaFalseSemNada covers: neither the database nor an env
// var has a value ⇒ GET /integrations lists "fake" with configurada:false.
func TestListIntegrationsConfiguradaFalseSemNada(t *testing.T) {
	h, _ := setupIntegrationsServer(t)
	rec := do(t, h, http.MethodGet, "/api/v1/integrations", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, quero 200 (corpo=%s)", rec.Code, rec.Body.String())
	}
	var body integrationsListDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decodificar: %v", err)
	}
	if len(body.Integrations) != 1 {
		t.Fatalf("Integrations = %v, quero 1 item", body.Integrations)
	}
	item := body.Integrations[0]
	if item.Slug != "fake" || item.Configurada {
		t.Errorf("item = %+v, quero slug=fake configurada=false", item)
	}
}

// TestGetIntegrationEnvVarOrigemEnv covers: setting the env var (without touching the
// database) makes GET /integrations return configurada:true and GET
// /integrations/fake return the token field with origem:"env", definido:true,
// WITHOUT the "valor" key (it is secret).
func TestGetIntegrationEnvVarOrigemEnv(t *testing.T) {
	t.Setenv("MYMEDIADB_TESTE_FAKE_TOKEN", "do-ambiente")
	h, _ := setupIntegrationsServer(t)

	recList := do(t, h, http.MethodGet, "/api/v1/integrations", nil)
	var list integrationsListDTO
	if err := json.Unmarshal(recList.Body.Bytes(), &list); err != nil {
		t.Fatalf("decodificar lista: %v", err)
	}
	if !list.Integrations[0].Configurada {
		t.Error("configurada deveria ser true com a env var setada")
	}

	rec := do(t, h, http.MethodGet, "/api/v1/integrations/fake", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, quero 200 (corpo=%s)", rec.Code, rec.Body.String())
	}
	corpo := decodeMap(t, rec.Body)
	tokenCampo := campoPorNome(t, corpo, "token")
	if tokenCampo["origem"] != "env" {
		t.Errorf("origem = %v, quero env", tokenCampo["origem"])
	}
	if tokenCampo["definido"] != true {
		t.Errorf("definido = %v, quero true", tokenCampo["definido"])
	}
	if _, existe := tokenCampo["valor"]; existe {
		t.Errorf("campo secreto NUNCA deveria devolver \"valor\": %v", tokenCampo)
	}
}

// TestPutIntegrationGravaNoBancoComPrecedencia covers: PUT writes to the database, and
// the following GET reports origem:"env" (the environment still wins, ADR-0056) plus
// `sobrescrito_pelo_ambiente:true` — the warning the screen renders so the owner knows the
// value he just saved is being ignored.
func TestPutIntegrationGravaNoBancoComPrecedencia(t *testing.T) {
	t.Setenv("MYMEDIADB_TESTE_FAKE_TOKEN", "do-ambiente")
	h, _ := setupIntegrationsServer(t)

	valor := "abc"
	rec := do(t, h, http.MethodPut, "/api/v1/integrations/fake",
		map[string]any{"valores": map[string]*string{"token": &valor}})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, quero 200 (corpo=%s)", rec.Code, rec.Body.String())
	}
	corpoPut := decodeMap(t, rec.Body)
	if got := campoPorNome(t, corpoPut, "token")["origem"]; got != "env" {
		t.Errorf("origem no eco do PUT = %v, quero env (o ambiente vence)", got)
	}
	if campoPorNome(t, corpoPut, "token")["sobrescrito_pelo_ambiente"] != true {
		t.Errorf("sobrescrito_pelo_ambiente = %v, quero true (o banco TEM valor e perde)",
			campoPorNome(t, corpoPut, "token")["sobrescrito_pelo_ambiente"])
	}

	recGet := do(t, h, http.MethodGet, "/api/v1/integrations/fake", nil)
	corpoGet := decodeMap(t, recGet.Body)
	if got := campoPorNome(t, corpoGet, "token")["origem"]; got != "env" {
		t.Errorf("GET após PUT: origem = %v, quero env", got)
	}
}

// TestIntegrationBancoVenceSemEnv: with no environment variable the database value is the
// effective source and there is NO warning (nothing is being ignored).
func TestIntegrationBancoVenceSemEnv(t *testing.T) {
	h, _ := setupIntegrationsServer(t)
	valor := "abc"
	do(t, h, http.MethodPut, "/api/v1/integrations/fake",
		map[string]any{"valores": map[string]*string{"token": &valor}})

	corpo := decodeMap(t, do(t, h, http.MethodGet, "/api/v1/integrations/fake", nil).Body)
	campo := campoPorNome(t, corpo, "token")
	if campo["origem"] != "banco" {
		t.Errorf("origem = %v, quero banco", campo["origem"])
	}
	if campo["sobrescrito_pelo_ambiente"] != false {
		t.Errorf("sobrescrito_pelo_ambiente = %v, quero false", campo["sobrescrito_pelo_ambiente"])
	}
}

// TestPutIntegrationNullRemoveOverride covers: PUT with {"token":null}
// removes the override — GET shows origem:"env" again (the env var is still
// set).
func TestPutIntegrationNullRemoveOverride(t *testing.T) {
	t.Setenv("MYMEDIADB_TESTE_FAKE_TOKEN", "do-ambiente")
	h, _ := setupIntegrationsServer(t)

	valor := "abc"
	do(t, h, http.MethodPut, "/api/v1/integrations/fake",
		map[string]any{"valores": map[string]*string{"token": &valor}})

	rec := do(t, h, http.MethodPut, "/api/v1/integrations/fake",
		map[string]any{"valores": map[string]*string{"token": nil}})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT (null) status = %d, quero 200 (corpo=%s)", rec.Code, rec.Body.String())
	}
	corpo := decodeMap(t, rec.Body)
	if got := campoPorNome(t, corpo, "token")["origem"]; got != "env" {
		t.Errorf("origem após remover override = %v, quero env", got)
	}
}

// TestPutIntegrationNullSemEnvVoltaParaNenhum covers the variant of the criterion
// above without an env var set: removing the override falls into origem:"nenhum".
func TestPutIntegrationNullSemEnvVoltaParaNenhum(t *testing.T) {
	h, _ := setupIntegrationsServer(t)

	valor := "abc"
	do(t, h, http.MethodPut, "/api/v1/integrations/fake",
		map[string]any{"valores": map[string]*string{"token": &valor}})

	rec := do(t, h, http.MethodPut, "/api/v1/integrations/fake",
		map[string]any{"valores": map[string]*string{"token": nil}})
	corpo := decodeMap(t, rec.Body)
	campo := campoPorNome(t, corpo, "token")
	if campo["origem"] != "nenhum" || campo["definido"] != false {
		t.Errorf("campo após remover sem env = %v, quero origem=nenhum definido=false", campo)
	}
}

// TestGetIntegrationInexistente404 covers: GET /integrations/inexistente → 404.
func TestGetIntegrationInexistente404(t *testing.T) {
	h, _ := setupIntegrationsServer(t)
	rec := do(t, h, http.MethodGet, "/api/v1/integrations/inexistente", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, quero 404 (corpo=%s)", rec.Code, rec.Body.String())
	}
	checkErrorShape(t, rec, "not_found")
}

// TestPutIntegrationInexistente404 covers the same 404 on PUT.
func TestPutIntegrationInexistente404(t *testing.T) {
	h, _ := setupIntegrationsServer(t)
	valor := "x"
	rec := do(t, h, http.MethodPut, "/api/v1/integrations/inexistente",
		map[string]any{"valores": map[string]*string{"token": &valor}})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, quero 404 (corpo=%s)", rec.Code, rec.Body.String())
	}
	checkErrorShape(t, rec, "not_found")
}

// TestPutIntegrationValoresVazio422 covers: PUT {"valores":{}} → 422.
func TestPutIntegrationValoresVazio422(t *testing.T) {
	h, _ := setupIntegrationsServer(t)
	rec := do(t, h, http.MethodPut, "/api/v1/integrations/fake",
		map[string]any{"valores": map[string]*string{}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, quero 422 (corpo=%s)", rec.Code, rec.Body.String())
	}
	checkErrorShape(t, rec, "invalid_body")
}

// TestPutIntegrationCampoDesconhecido422 covers: PUT with a key that is not
// a Campo of the Descriptor → 422.
func TestPutIntegrationCampoDesconhecido422(t *testing.T) {
	h, _ := setupIntegrationsServer(t)
	valor := "x"
	rec := do(t, h, http.MethodPut, "/api/v1/integrations/fake",
		map[string]any{"valores": map[string]*string{"campo_que_nao_existe": &valor}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, quero 422 (corpo=%s)", rec.Code, rec.Body.String())
	}
	checkErrorShape(t, rec, "invalid_body")
}

// TestGetIntegrationCampoNaoSecretoMostraValor proves that a
// NON-secret field ("modo", without an env var) shows "valor" in the JSON when there is an
// effective value written in the database — only the secret one is masked.
func TestGetIntegrationCampoNaoSecretoMostraValor(t *testing.T) {
	h, _ := setupIntegrationsServer(t)
	valor := "avancado"
	do(t, h, http.MethodPut, "/api/v1/integrations/fake",
		map[string]any{"valores": map[string]*string{"modo": &valor}})

	rec := do(t, h, http.MethodGet, "/api/v1/integrations/fake", nil)
	corpo := decodeMap(t, rec.Body)
	modoCampo := campoPorNome(t, corpo, "modo")
	if modoCampo["valor"] != "avancado" {
		t.Errorf("valor do campo não-secreto = %v, quero avancado", modoCampo["valor"])
	}
}

// TestPutIntegrationParcialNaoAfetaOutrosCampos proves that the PUT is PARTIAL:
// writing "modo" does not erase a "token" written before.
func TestPutIntegrationParcialNaoAfetaOutrosCampos(t *testing.T) {
	h, _ := setupIntegrationsServer(t)
	tokenVal := "abc"
	do(t, h, http.MethodPut, "/api/v1/integrations/fake",
		map[string]any{"valores": map[string]*string{"token": &tokenVal}})

	modoVal := "avancado"
	rec := do(t, h, http.MethodPut, "/api/v1/integrations/fake",
		map[string]any{"valores": map[string]*string{"modo": &modoVal}})
	corpo := decodeMap(t, rec.Body)
	tokenCampo := campoPorNome(t, corpo, "token")
	if tokenCampo["origem"] != "banco" || tokenCampo["definido"] != true {
		t.Errorf("token deveria continuar gravado após PUT parcial de modo: %v", tokenCampo)
	}
}
