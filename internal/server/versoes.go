package server

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
)

// Versions of the same movie (issue #152, ADR-0050).
//
// A version is not a row of its own: it is a media_file that carries a version_label
// (read from the name by the scanner, see naming.VersaoDoArquivo) and shares a folder
// with its siblings. The LABEL is stored; the ORDER IS NOT -- a stored rank goes stale
// the moment a copy is added or removed, so it is computed here, on every read.
//
// The order is the standard's own (Jellyfin, row 8 of #147): resolution DESCENDING,
// then alphabetically; the first one is the default.

// versaoNaLista is what the file DTO needs to know about its own group.
type versaoNaLista struct {
	rank   int64
	total  int64
	padrao bool
}

// ordenarVersoes groups the files of one entity by folder, orders each group and
// answers, per media_file id, its rank/total/default. A file without a label is not
// part of any group.
func ordenarVersoes(files []sqlcgen.MediaFile) map[string]versaoNaLista {
	grupos := map[string][]sqlcgen.MediaFile{}
	for _, f := range files {
		if !f.VersionLabel.Valid || strings.TrimSpace(f.VersionLabel.String) == "" {
			continue
		}
		dir := filepath.Dir(f.Path)
		grupos[dir] = append(grupos[dir], f)
	}

	saida := make(map[string]versaoNaLista, len(files))
	for _, irmas := range grupos {
		total := int64(len(irmas))
		sort.SliceStable(irmas, func(i, j int) bool {
			ai, aj := alturaDoVideo(irmas[i].MediainfoJson), alturaDoVideo(irmas[j].MediainfoJson)
			if ai != aj {
				return ai > aj // resolution descending
			}
			li := strings.ToLower(strings.TrimSpace(irmas[i].VersionLabel.String))
			lj := strings.ToLower(strings.TrimSpace(irmas[j].VersionLabel.String))
			if li != lj {
				return li < lj // then alphabetically
			}
			return irmas[i].Path < irmas[j].Path
		})
		for i, f := range irmas {
			saida[f.ID] = versaoNaLista{rank: int64(i + 1), total: total, padrao: i == 0}
		}
	}
	return saida
}

// mediainfoVideo is the slice of the stored JSON this decision needs.
type mediainfoVideo struct {
	Video []struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"video"`
}

// alturaDoVideo reads the vertical resolution from the stored mediainfo JSON. 0 when
// the JSON is absent or carries no video track -- exactly the "unknown" value the
// ordering needs: an unknown resolution loses to a known one.
//
// The JSON is the shape the catalog itself writes (`{"video":[{"width":…,"height":…}]}`),
// never re-probed from disk: answering a list never touches the library.
func alturaDoVideo(mi sql.NullString) int {
	if !mi.Valid || mi.String == "" {
		return 0
	}
	var v mediainfoVideo
	if err := json.Unmarshal([]byte(mi.String), &v); err != nil || len(v.Video) == 0 {
		return 0
	}
	if v.Video[0].Height > 0 {
		return v.Video[0].Height
	}
	return v.Video[0].Width // some containers report only the width
}
