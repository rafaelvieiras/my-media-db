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
	if len(campos) != 2 {
		t.Fatalf("campos = %d, quero 2 (api_key + tipos)", len(campos))
	}
	c := campos[0]
	if c.Nome != "api_key" || c.Tipo != "secret" || c.EnvVar != "MYMEDIADB_FANARTTV_API_KEY" {
		t.Fatalf("campo = %+v, quero api_key/secret/MYMEDIADB_FANARTTV_API_KEY", c)
	}
	tipos := campos[1]
	if tipos.Nome != "tipos" || tipos.Tipo != "multi" || len(tipos.Opcoes) != 3 {
		t.Fatalf("campo tipos = %+v, quero multi com 3 opções", tipos)
	}
	if d.Configurada(map[string]string{}) {
		t.Fatal("Configurada(sem chave) = true, quero false")
	}
	if !d.Configurada(map[string]string{"api_key": "x"}) {
		t.Fatal("Configurada(com chave) = false, quero true")
	}
}

// TestTiposHabilitados cobre a resolução do campo `tipos` (ADR-0057): ausente/vazio usa o
// padrão documentado; preenchido respeita a escolha; e Habilita() nunca aceita um tipo que
// o fanart.tv não serve.
func TestTiposHabilitados(t *testing.T) {
	if got := TiposHabilitados(map[string]string{}); len(got) != 3 {
		t.Fatalf("padrão = %v, quero movie/tv/artista", got)
	}
	if got := TiposHabilitados(map[string]string{"tipos": "movie, artista"}); len(got) != 2 || got[1] != "artista" {
		t.Fatalf("tipos = %v, quero [movie artista]", got)
	}
	cred := Credencial{APIKey: "k", Tipos: TiposHabilitados(map[string]string{"tipos": "movie"})}
	if !cred.Habilita("movie") {
		t.Error("movie deveria estar habilitado")
	}
	if cred.Habilita("tv") || cred.Habilita("episode") {
		t.Error("só movie estava habilitado")
	}
	if (Credencial{APIKey: "k"}).Habilita("episode") {
		t.Error("episode não existe no fanart.tv e nunca pode ser habilitado")
	}
}
