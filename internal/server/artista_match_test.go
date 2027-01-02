package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
)

func TestArtistaDoPluginReadsExtensionData(t *testing.T) {
	ent := sqlcgen.Entity{
		ExtensionDataJson: sql.NullString{
			String: `{"plugin.imvdb@1":{"artist":"Sting","year":1993}}`,
			Valid:  true,
		},
	}
	if got := artistaDoPlugin(ent); got != "Sting" {
		t.Fatalf("artistaDoPlugin = %q, want Sting", got)
	}
	if got := artistaDoPlugin(sqlcgen.Entity{}); got != "" {
		t.Fatalf("artistaDoPlugin sem extension_data = %q, want empty", got)
	}
	nonPlugin := sqlcgen.Entity{ExtensionDataJson: sql.NullString{
		String: `{"core.music@1":{"artist":"Wrong"},"plugin.imvdb@1":{"artist":"Sting"}}`,
		Valid:  true,
	}}
	if got := artistaDoPlugin(nonPlugin); got != "Sting" {
		t.Fatalf("artistaDoPlugin non-plugin = %q, want Sting", got)
	}
	onlyNonPlugin := sqlcgen.Entity{ExtensionDataJson: sql.NullString{
		String: `{"core.music@1":{"artist":"Wrong"}}`,
		Valid:  true,
	}}
	if got := artistaDoPlugin(onlyNonPlugin); got != "" {
		t.Fatalf("artistaDoPlugin only non-plugin = %q, want empty", got)
	}
	mbNamespace := sqlcgen.Entity{ExtensionDataJson: sql.NullString{
		String: `{"core.musicbrainz@1":{"artist":"Sting","album":"Ten Summoner's Tales"}}`,
		Valid:  true,
	}}
	if got := artistaDoPlugin(mbNamespace); got != "Sting" {
		t.Fatalf("artistaDoPlugin core.musicbrainz = %q, want Sting", got)
	}
}

func TestFiltrarPorArtistaDisambiguaTitulosHomonimos(t *testing.T) {
	candidatos := []provider.ResultadoExterno{
		{SourceID: "1", Title: "Shape of My Heart", Artists: []string{"Backstreet Boys"}},
		{SourceID: "2", Title: "Shape of My Heart", Artists: []string{"Sting"}},
		{SourceID: "3", Title: "Shape of My Heart"},
	}
	filtrados := filtrarPorArtista(candidatos, "Sting")
	if len(filtrados) != 2 {
		t.Fatalf("filtrados = %+v, want Sting + candidato sem artistas", filtrados)
	}
	if filtrados[0].SourceID != "2" || filtrados[1].SourceID != "3" {
		t.Fatalf("ids = %s,%s, want 2,3", filtrados[0].SourceID, filtrados[1].SourceID)
	}
	if len(filtrarPorArtista(candidatos, "")) != 3 {
		t.Fatal("sem artista consultado, todos os candidatos devem passar")
	}
}

func TestArtistaCombinaTokensETokensParciais(t *testing.T) {
	cases := []struct {
		name      string
		consulta  string
		candidato []string
		want      bool
	}{
		{"exato", "Sting", []string{"Sting"}, true},
		{"colaboracao", "Sting", []string{"Sting, Shaggy"}, true},
		{"artista errado", "Sting", []string{"Backstreet Boys"}, false},
		{"sem artistas", "Sting", nil, true},
		{"multiplas palavras", "The Police", []string{"The Police"}, true},
		{"diferente", "The Police", []string{"Sting"}, false},
		{"stopword the", "The Police", []string{"The Killers"}, false},
		{"acento", "Beyoncé", []string{"Beyonce"}, true},
		{"colaboracao completa", "Sting, Shaggy", []string{"Sting", "Shaggy"}, true},
		{"colaboracao incompleta", "Sting, Shaggy", []string{"Sting"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := artistaCombina(tc.consulta, tc.candidato); got != tc.want {
				t.Fatalf("artistaCombina(%q, %v) = %v, want %v", tc.consulta, tc.candidato, got, tc.want)
			}
		})
	}
}

func TestTituloContemArtista(t *testing.T) {
	if !tituloContemArtista("ABBA - Mamma Mia", "ABBA") {
		t.Fatal("titulo com o artista nao deve repetir o prefixo")
	}
	if tituloContemArtista("Mamma Mia", "ABBA") {
		t.Fatal("titulo sem o artista deve receber o prefixo")
	}
}

type artistaMatchProvider struct {
	termos []string
}

func (p *artistaMatchProvider) Nome() string                   { return "imvdb" }
func (p *artistaMatchProvider) SupportsEntityType(string) bool { return true }
func (p *artistaMatchProvider) Buscar(_ context.Context, termo, _, _ string) ([]provider.ResultadoExterno, error) {
	p.termos = append(p.termos, termo)
	if strings.Contains(termo, "Sting") {
		return []provider.ResultadoExterno{{
			Source: "imvdb", SourceID: "wrong", Type: "music_video",
			Title: "Shape of My Heart", Year: strp("1993"),
			Artists: []string{"Backstreet Boys"},
		}}, nil
	}
	return []provider.ResultadoExterno{{
		Source: "imvdb", SourceID: "right", Type: "music_video",
		Title: "Shape of My Heart", Year: strp("1993"),
		Artists: []string{"Sting"},
	}}, nil
}
func (p *artistaMatchProvider) BuscarDetalhe(context.Context, string, string, []string) (json.RawMessage, error) {
	return nil, nil
}
func (p *artistaMatchProvider) MapearDetalhe(json.RawMessage) (map[string]any, error) {
	return nil, nil
}

func TestMelhorCandidatoExternoDisambiguaPorArtistaEFazFallback(t *testing.T) {
	p := &artistaMatchProvider{}
	s := New("test", nil, WithSearchProvider(p))
	s.pluginEntityTypes = map[string]bool{"music_video": true}
	ent := sqlcgen.Entity{
		ID: "e1", Type: "music_video", Title: "Shape of My Heart",
		ExtensionDataJson: sql.NullString{String: `{"plugin.imvdb@1":{"artist":"Sting"}}`, Valid: true},
	}
	got, err := s.melhorCandidatoExternoEntre(context.Background(), ent, []consultaTituloAno{{Titulo: "Shape of My Heart"}}, "")
	if err != nil {
		t.Fatalf("melhorCandidatoExternoEntre: %v", err)
	}
	if !got.Achou || got.Score < LimiarAutoMatch || got.Candidato.SourceID != "right" {
		t.Fatalf("resultado = %+v, want right com score alto", got)
	}
	if len(p.termos) != 2 || p.termos[0] != "Sting Shape of My Heart" || p.termos[1] != "Shape of My Heart" {
		t.Fatalf("termos = %v, want busca com artista e fallback sem artista", p.termos)
	}
}

type musicbrainzVideoStub struct{ artistaMatchProvider }

func (p *musicbrainzVideoStub) Nome() string { return "musicbrainz" }

func TestCandidatoPorIdentidadeAtualLeMbidDoMusicBrainz(t *testing.T) {
	p := &musicbrainzVideoStub{}
	s := New("test", nil, WithSearchProvider(p))
	s.pluginEntityTypes = map[string]bool{"music_video": true}
	ent := sqlcgen.Entity{
		ID: "e1", Type: "music_video", Title: "Shape of My Heart",
		ExternalIdsJson: sql.NullString{String: `{"mbid":"rec-1"}`, Valid: true},
	}
	cand, ok := s.candidatoPorIdentidadeAtual(ent)
	if !ok || cand.Source != "musicbrainz" || cand.SourceID != "rec-1" {
		t.Fatalf("candidato = %+v ok=%v", cand, ok)
	}
}

type pluginSearchStub struct {
	nome   string
	res    []provider.ResultadoExterno
	err    error
	termos []string
}

func (p *pluginSearchStub) Nome() string                   { return p.nome }
func (p *pluginSearchStub) SupportsEntityType(string) bool { return true }
func (p *pluginSearchStub) Buscar(_ context.Context, termo, _, _ string) ([]provider.ResultadoExterno, error) {
	p.termos = append(p.termos, termo)
	if p.err != nil {
		return nil, p.err
	}
	return p.res, nil
}
func (p *pluginSearchStub) BuscarDetalhe(context.Context, string, string, []string) (json.RawMessage, error) {
	return nil, nil
}
func (p *pluginSearchStub) MapearDetalhe(json.RawMessage) (map[string]any, error) { return nil, nil }

func TestBuscarExternoPluginTypeUsaFallbackSoQuandoFalha(t *testing.T) {
	imvdb := &pluginSearchStub{nome: "imvdb", res: []provider.ResultadoExterno{{Source: "imvdb", SourceID: "1", Type: "music_video", Title: "Mamma Mia"}}}
	mb := &pluginSearchStub{nome: "musicbrainz", res: []provider.ResultadoExterno{{Source: "musicbrainz", SourceID: "2", Type: "music_video", Title: "Mamma Mia"}}}
	s := New("test", nil, WithSearchProvider(imvdb, mb))
	s.pluginEntityTypes = map[string]bool{"music_video": true}

	got, ok := s.buscarExterno(context.Background(), "Mamma Mia", "music_video", "")
	if !ok || len(got) != 1 || got[0].Source != "imvdb" {
		t.Fatalf("got = %+v ok=%v, want only imvdb", got, ok)
	}
	if len(mb.termos) != 0 {
		t.Fatalf("musicbrainz nao deveria ser consultado quando imvdb respondeu: %v", mb.termos)
	}

	imvdbFalha := &pluginSearchStub{nome: "imvdb", err: errors.New("403")}
	s2 := New("test", nil, WithSearchProvider(imvdbFalha, mb))
	s2.pluginEntityTypes = map[string]bool{"music_video": true}
	got, ok = s2.buscarExterno(context.Background(), "Mamma Mia", "music_video", "")
	if !ok || len(got) != 1 || got[0].Source != "musicbrainz" {
		t.Fatalf("fallback = %+v ok=%v, want musicbrainz", got, ok)
	}
	if len(imvdbFalha.termos) != 1 || len(mb.termos) != 1 {
		t.Fatalf("chamadas = imvdb:%v mb:%v", imvdbFalha.termos, mb.termos)
	}
}
