package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
)

// The version group of a movie: two files in ONE folder with labels (label stored by the
// scanner), the ordering derived on read. The order is the standard's own -- resolution
// descending, first is the default -- and a file without a label is not a version.
func TestOrdenarVersoes(t *testing.T) {
	mi := func(height int) sql.NullString {
		return sql.NullString{
			Valid:  true,
			String: `{"video":[{"width":3840,"height":` + itoa(height) + `}]}`,
		}
	}
	rotulo := func(s string) sql.NullString { return sql.NullString{Valid: true, String: s} }
	arquivo := func(id, path string, altura int, label string) sqlcgen.MediaFile {
		f := sqlcgen.MediaFile{ID: id, Path: path, MediainfoJson: mi(altura)}
		if label != "" {
			f.VersionLabel = rotulo(label)
		}
		return f
	}

	files := []sqlcgen.MediaFile{
		arquivo("a", "/lib/Movie (2019)/Movie (2019) - 1080p.mkv", 1080, "1080p"),
		arquivo("b", "/lib/Movie (2019)/Movie (2019) - 2160p.mkv", 2160, "2160p"),
		arquivo("c", "/lib/Movie (2019)/Movie (2019).mkv", 2160, ""), // plain file: not a version
	}
	grupos := ordenarVersoes(files)

	if g := grupos["b"]; g.rank != 1 || g.total != 2 || !g.padrao {
		t.Fatalf("2160p = %+v, quer rank 1/2 padrão", g)
	}
	if g := grupos["a"]; g.rank != 2 || g.total != 2 || g.padrao {
		t.Fatalf("1080p = %+v, quer rank 2/2 não-padrão", g)
	}
	if g, ok := grupos["c"]; ok {
		t.Fatalf("o arquivo sem rótulo entrou no grupo de versões: %+v", g)
	}
}

// A tie in resolution is broken alphabetically, and an unknown resolution loses to a
// known one -- the standard says "resolution descending, otherwise alphabetically".
func TestOrdenarVersoesDesempate(t *testing.T) {
	rotulo := func(s string) sql.NullString { return sql.NullString{Valid: true, String: s} }
	semMediaInfo := sql.NullString{}
	files := []sqlcgen.MediaFile{
		{ID: "z", Path: "/lib/M/M - Director's Cut.mkv", VersionLabel: rotulo("Director's Cut")},
		{ID: "a", Path: "/lib/M/M - Extended.mkv", VersionLabel: rotulo("Extended")},
		{
			ID: "n", Path: "/lib/M/M - 1080p.mkv", VersionLabel: rotulo("1080p"),
			MediainfoJson: sql.NullString{Valid: true, String: `{"video":[{"height":1080}]}`},
		},
	}
	grupos := ordenarVersoes(files)

	if g := grupos["n"]; g.rank != 1 || !g.padrao {
		t.Fatalf("a versão com resolução conhecida deveria ser a primeira: %+v", g)
	}
	// Then the two without resolution, alphabetically: "Director's Cut" before "Extended".
	if g := grupos["z"]; g.rank != 2 {
		t.Fatalf("Director's Cut = %+v, quer rank 2", g)
	}
	if g := grupos["a"]; g.rank != 3 {
		t.Fatalf("Extended = %+v, quer rank 3", g)
	}
	if grupos["z"].total != 3 || grupos["a"].total != 3 {
		t.Fatalf("total = %d/%d, quer 3", grupos["z"].total, grupos["a"].total)
	}
	_ = semMediaInfo
}

// A folder with a single labeled file is still a group of one: rank 1 of 1, default.
func TestOrdenarVersoesGrupoDeUm(t *testing.T) {
	files := []sqlcgen.MediaFile{{
		ID:           "solo",
		Path:         "/lib/M/M - 2160p.mkv",
		VersionLabel: sql.NullString{Valid: true, String: "2160p"},
	}}
	g := ordenarVersoes(files)["solo"]
	if g.rank != 1 || g.total != 1 || !g.padrao {
		t.Fatalf("grupo de um = %+v, quer 1/1 padrão", g)
	}
}

// Files in DIFFERENT folders are different groups, even with the same label: the folder
// is what makes them versions of the same work (and #70 is about which folder it is).
func TestOrdenarVersoesPastasDiferentes(t *testing.T) {
	files := []sqlcgen.MediaFile{
		{ID: "x", Path: "/lib/A/M - 1080p.mkv", VersionLabel: sql.NullString{Valid: true, String: "1080p"}},
		{ID: "y", Path: "/lib/B/M - 1080p.mkv", VersionLabel: sql.NullString{Valid: true, String: "1080p"}},
	}
	grupos := ordenarVersoes(files)
	for _, id := range []string{"x", "y"} {
		if g := grupos[id]; g.rank != 1 || g.total != 1 {
			t.Fatalf("%s = %+v, quer 1/1 (grupo separado)", id, g)
		}
	}
}

// The endpoint carries the derived fields, so a client never has to re-derive the order.
func TestArquivosExpoemVersoes(t *testing.T) {
	h, d := setupEntitiesServer(t)
	semearEntity(t, d, "e1", "movie", "Movie")
	versao := func(id, path, label string, altura int) {
		p := sqlcgen.CriarMediaFileParams{
			ID:              id,
			EntityID:        "e1",
			Path:            path,
			State:           "present",
			VersionLabel:    sql.NullString{Valid: true, String: label},
			MatchConfidence: sql.NullFloat64{Float64: 0.9, Valid: true},
			MediainfoJson: sql.NullString{
				Valid:  true,
				String: `{"video":[{"height":` + itoa(altura) + `}]}`,
			},
		}
		if _, err := escrita(t, d).CriarMediaFile(context.Background(), p); err != nil {
			t.Fatalf("CriarMediaFile(%s): %v", id, err)
		}
	}
	versao("v1", "/lib/Movie (2019)/Movie (2019) - 1080p.mkv", "1080p", 1080)
	versao("v2", "/lib/Movie (2019)/Movie (2019) - 2160p.mkv", "2160p", 2160)

	rec := do(t, h, http.MethodGet, "/api/v1/entities/e1/files", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, quero 200 (corpo=%s)", rec.Code, rec.Body.String())
	}
	var out filesListDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decodificar: %v", err)
	}
	porRotulo := map[string]mediaFileDTO{}
	for _, f := range out.Items {
		if f.VersionLabel == nil {
			t.Fatalf("arquivo sem rótulo na resposta: %+v", f)
		}
		porRotulo[*f.VersionLabel] = f
	}
	alto := porRotulo["2160p"]
	if alto.VersionRank == nil || *alto.VersionRank != 1 || alto.VersionTotal == nil || *alto.VersionTotal != 2 || !alto.IsDefaultVersion {
		t.Fatalf("2160p = %+v, quer rank 1/2 default", alto)
	}
	baixo := porRotulo["1080p"]
	if baixo.VersionRank == nil || *baixo.VersionRank != 2 || baixo.IsDefaultVersion {
		t.Fatalf("1080p = %+v, quer rank 2/2 não-default", baixo)
	}
}

// itoa is the tiny int-to-string the fixtures need; kept local so the test data reads as
// JSON instead of fmt verbs.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
