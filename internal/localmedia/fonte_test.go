package localmedia

// fonte_test.go covers the source attribution of the destination (issue #165). The measured
// defect: a work catalogued under TWO library sources has the MOUNT ROOT as the common prefix
// of its folders, so the destination was "/media" -- above every source, refused by the
// writability guard, and the entity failed on every run of the job.

import (
	"errors"
	"strings"
	"testing"
)

// duasFontes é o layout medido em produção (06/dez/2026): a mesma série no share legado e no
// share novo. O arquivo MAIS ANTIGO está no legado, então é ele que nomeia a arte.
func duasFontesSerie() (Entity, []MediaFile, []Entity, []string) {
	ent := Entity{ID: "serie1", Type: TipoSerie}
	files := []MediaFile{
		{EntityID: "serie1", Path: "/media/antigo/Videos/Seriados/Show/Season 01/S01E01.mkv", State: "present", CreatedAt: "2023-01-01T00:00:00.000Z"},
		{EntityID: "serie1", Path: "/media/antigo/Videos/Seriados/Show/Season 02/S02E01.mkv", State: "present", CreatedAt: "2023-02-01T00:00:00.000Z"},
		{EntityID: "serie1", Path: "/media/videos/Series/Show/Season 01/S01E01.mkv", State: "present", CreatedAt: "2025-06-01T00:00:00.000Z"},
	}
	raizes := []string{"/media/antigo/Videos/Seriados", "/media/videos/Series", "/media/musica"}
	return ent, files, nil, raizes
}

// TestDiretorioDestinoObraEmDuasFontesFicaNaFonteDoArquivoPrimario: o prefixo comum de duas
// árvores é "/media" (a raiz do mount). A resposta correta é a pasta da obra DENTRO da fonte
// que guarda o arquivo mais antigo -- o mesmo arquivo que dá nome ao poster.
func TestDiretorioDestinoObraEmDuasFontesFicaNaFonteDoArquivoPrimario(t *testing.T) {
	ent, files, ancestors, raizes := duasFontesSerie()
	dir, ok, err := DiretorioDestino(ent, files, ancestors, raizes)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if !ok {
		t.Fatal("ok = false, queria true")
	}
	if dir != "/media/antigo/Videos/Seriados/Show" {
		t.Fatalf("dir = %q, quero /media/antigo/Videos/Seriados/Show (nunca /media)", dir)
	}
}

// TestDiretorioDestinoTemporadaEmDuasFontes: as 12 temporadas que falhavam no job caem no
// mesmo caminho -- a temporada resolve pelo alvo série, e a série vive em duas fontes.
func TestDiretorioDestinoTemporadaEmDuasFontes(t *testing.T) {
	_, files, _, raizes := duasFontesSerie()
	ent := Entity{ID: "season1", Type: TipoTemporada}
	ancestors := []Entity{{ID: "serie1", Type: TipoSerie}}
	dir, ok, err := DiretorioDestino(ent, files, ancestors, raizes)
	if err != nil || !ok {
		t.Fatalf("dir = %q ok=%v err=%v, quero a raiz da série no legado", dir, ok, err)
	}
	if dir != "/media/antigo/Videos/Seriados/Show" {
		t.Fatalf("dir = %q, quero /media/antigo/Videos/Seriados/Show", dir)
	}
}

// TestDiretorioDestinoFilmeEmDuasFontes: o mesmo para um tipo folha (filme em duas árvores).
func TestDiretorioDestinoFilmeEmDuasFontes(t *testing.T) {
	ent := Entity{ID: "movie1", Type: "movie"}
	files := []MediaFile{
		{EntityID: "movie1", Path: "/media/antigo/Videos/Filmes/Filme (1995)/a.mkv", State: "present", CreatedAt: "2023-01-01T00:00:00.000Z"},
		{EntityID: "movie1", Path: "/media/videos/Filmes/Filme (1995)/b.mkv", State: "present", CreatedAt: "2025-01-01T00:00:00.000Z"},
	}
	raizes := []string{"/media/antigo/Videos/Filmes", "/media/videos/Filmes"}
	dir, ok, err := DiretorioDestino(ent, files, nil, raizes)
	if err != nil || !ok || dir != "/media/antigo/Videos/Filmes/Filme (1995)" {
		t.Fatalf("dir = %q ok=%v err=%v, quero /media/antigo/Videos/Filmes/Filme (1995)", dir, ok, err)
	}
}

// TestDiretorioDestinoUmaFonteNaoMuda: uma obra dentro de UMA fonte continua exatamente como
// antes -- a fonte só é consultada para decidir o caso em que o prefixo cai acima de todas.
func TestDiretorioDestinoUmaFonteNaoMuda(t *testing.T) {
	ent := Entity{ID: "serie1", Type: TipoSerie}
	files := []MediaFile{
		{EntityID: "serie1", Path: "/media/videos/Series/Show/Season 01/S01E01.mkv", State: "present", CreatedAt: "2024-01-01T00:00:00.000Z"},
		{EntityID: "serie1", Path: "/media/videos/Series/Show/Season 02/S02E01.mkv", State: "present", CreatedAt: "2024-02-01T00:00:00.000Z"},
	}
	raizes := []string{"/media/antigo/Videos/Seriados", "/media/videos/Series"}
	dir, ok, err := DiretorioDestino(ent, files, nil, raizes)
	if err != nil || !ok || dir != "/media/videos/Series/Show" {
		t.Fatalf("dir = %q ok=%v err=%v, quero /media/videos/Series/Show", dir, ok, err)
	}
}

// TestDiretorioDestinoSemFontesMantemRegraAntiga: lista de fontes vazia (o banco não respondeu)
// não pode começar a recusar pastas -- a regra do prefixo continua sozinha, como antes.
func TestDiretorioDestinoSemFontesMantemRegraAntiga(t *testing.T) {
	ent, files, ancestors, _ := duasFontesSerie()
	dir, ok, err := DiretorioDestino(ent, files, ancestors, nil)
	if err != nil || !ok {
		t.Fatalf("dir = %q ok=%v err=%v, quero o prefixo comum sem erro", dir, ok, err)
	}
	if dir != "/media" {
		t.Fatalf("dir = %q, quero /media (o prefixo comum, sem fontes para julgar)", dir)
	}
}

// TestDiretorioDestinoForaDeTodaFonteViraErro: arquivo que nenhuma fonte registrada contém
// (share removido da configuração com os arquivos no lugar) não vira escrita silenciosa nem
// "nada faltando": é erro com a pasta calculada, o arquivo de origem e as fontes comparadas.
func TestDiretorioDestinoForaDeTodaFonteViraErro(t *testing.T) {
	ent := Entity{ID: "movie1", Type: "movie"}
	files := []MediaFile{
		{EntityID: "movie1", Path: "/mnt/fora/Filme/x.mkv", State: "present", CreatedAt: "2024-01-01T00:00:00.000Z"},
	}
	raizes := []string{"/media/videos/Filmes"}
	_, ok, err := DiretorioDestino(ent, files, nil, raizes)
	if ok {
		t.Fatal("ok = true, queria false (destino fora de todas as fontes)")
	}
	if !errors.Is(err, ErrDestinoForaDaBiblioteca) {
		t.Fatalf("err = %v, quero ErrDestinoForaDaBiblioteca", err)
	}
	msg := err.Error()
	for _, quero := range []string{"/mnt/fora/Filme", "/mnt/fora/Filme/x.mkv", "/media/videos/Filmes"} {
		if !strings.Contains(msg, quero) {
			t.Fatalf("mensagem = %q, quero mencionar %q", msg, quero)
		}
	}
}

// TestRaizQueContemPrefereAMaisLonga: com uma fonte dentro de outra, quem responde é a mais
// específica -- senão a pasta seria atribuída à raiz errada.
func TestRaizQueContemPrefereAMaisLonga(t *testing.T) {
	raizes := []string{"/media/videos", "/media/videos/Series"}
	raiz, ok := raizQueContem("/media/videos/Series/Show", raizes)
	if !ok || raiz != "/media/videos/Series" {
		t.Fatalf("raiz = %q ok=%v, quero /media/videos/Series", raiz, ok)
	}
	if _, ok := raizQueContem("/media/videos/Filmes", raizes); !ok {
		t.Fatal("a raiz menos específica deve responder pela pasta irmã")
	}
	// O prefixo textual NÃO é contenção de caminho: "/media/videos2" não está em "/media/videos".
	if _, ok := raizQueContem("/media/videos2/Filme", raizes); ok {
		t.Fatal("/media/videos2 não pertence a /media/videos")
	}
	// A própria raiz conta como dentro dela mesma.
	if raiz, ok := raizQueContem("/media/videos/Series", raizes); !ok || raiz != "/media/videos/Series" {
		t.Fatalf("raiz = %q ok=%v, quero a própria fonte", raiz, ok)
	}
}

// TestDiretorioDestinoSubirDeTemporadaNaoPodeSairDaFonte: se a fonte tem nome de pasta de
// temporada, o "sobe um nível" da série sairia da fonte. A invariante é conferida DEPOIS da
// correção, então o resultado é erro -- nunca uma pasta acima da fonte.
func TestDiretorioDestinoSubirDeTemporadaNaoPodeSairDaFonte(t *testing.T) {
	ent := Entity{ID: "serie1", Type: TipoSerie}
	files := []MediaFile{
		{EntityID: "serie1", Path: "/media/videos/Season 01/x.mkv", State: "present", CreatedAt: "2024-01-01T00:00:00.000Z"},
	}
	raizes := []string{"/media/videos/Season 01"}
	dir, ok, err := DiretorioDestino(ent, files, nil, raizes)
	if ok {
		t.Fatalf("ok = true com dir = %q, queria recusa (sairia da fonte)", dir)
	}
	if !errors.Is(err, ErrDestinoForaDaBiblioteca) {
		t.Fatalf("err = %v, quero ErrDestinoForaDaBiblioteca", err)
	}
}
