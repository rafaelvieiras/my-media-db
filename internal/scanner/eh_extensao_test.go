package scanner

import "testing"

// TestEhExtensaoDeMidia locks the filter the watch consults (and that the scan uses
// for its main content): video for movie/series libraries, audio for music, and a
// catalog artefact (NFO, poster) is NEVER main content in either of them.
func TestEhExtensaoDeMidia(t *testing.T) {
	casos := []struct {
		ext, content string
		quer         bool
	}{
		{".mkv", "series", true},
		{".MKV", "movie", true},
		{".mp3", "series", false},
		{".nfo", "series", false},
		{".jpg", "series", false},
		{".mp3", "music", true},
		{".FLAC", "music", true},
		{".mkv", "music", false},
		{".jpg", "music", false},
		{".nfo", "music", false},
	}
	for _, c := range casos {
		if got := EhExtensaoDeMidia(c.ext, c.content); got != c.quer {
			t.Errorf("EhExtensaoDeMidia(%q, %q) = %v, quero %v", c.ext, c.content, got, c.quer)
		}
	}
}
