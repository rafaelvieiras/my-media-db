package fanarttv

import "testing"

// TestDescriptorIntegracao covers the SCHEMA the Integrations screen renders: the slug is
// the URL key AND the registry key, there is exactly one secret field (the personal key)
// with the env var the deployment already used, and Configurada follows the same rule as
// Credencial (ADR-0023).
func TestDescriptorIntegracao(t *testing.T) {
	d := NovoDescriptorIntegracao()
	if d.Slug() != "fanarttv" {
		t.Fatalf("Slug = %q, quero fanarttv (também é a source do inventário)", d.Slug())
	}
	campos := d.Campos()
	if len(campos) != 1 {
		t.Fatalf("campos = %d, quero 1", len(campos))
	}
	c := campos[0]
	if c.Nome != "api_key" || c.Tipo != "secret" || c.EnvVar != "MYMEDIADB_FANARTTV_API_KEY" {
		t.Fatalf("campo = %+v, quero api_key/secret/MYMEDIADB_FANARTTV_API_KEY", c)
	}
	if d.Configurada(map[string]string{}) {
		t.Fatal("Configurada(sem chave) = true, quero false")
	}
	if !d.Configurada(map[string]string{"api_key": "x"}) {
		t.Fatal("Configurada(com chave) = false, quero true")
	}
}
