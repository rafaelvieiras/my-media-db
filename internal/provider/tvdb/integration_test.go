package tvdb

import "testing"

// TestDescriptorIntegracao covers the SCHEMA the Integrations screen renders: the slug, the
// single secret field with the env var the deployment already used, and Configurada
// following the same rule as Credencial (ADR-0023).
func TestDescriptorIntegracao(t *testing.T) {
	d := NovoDescriptorIntegracao()
	if d.Slug() != "tvdb" {
		t.Fatalf("Slug = %q, quero tvdb", d.Slug())
	}
	campos := d.Campos()
	if len(campos) != 1 {
		t.Fatalf("campos = %d, quero 1", len(campos))
	}
	c := campos[0]
	if c.Nome != "api_key" || c.Tipo != "secret" || c.EnvVar != "MYMEDIADB_TTDB_API_KEY" {
		t.Fatalf("campo = %+v, quero api_key/secret/MYMEDIADB_TTDB_API_KEY", c)
	}
	if d.Configurada(map[string]string{}) {
		t.Fatal("Configurada(sem chave) = true, quero false")
	}
	if !d.Configurada(map[string]string{"api_key": "x"}) {
		t.Fatal("Configurada(com chave) = false, quero true")
	}
}
