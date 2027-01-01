package pluginmgr

import (
	"context"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/librarytype"
)

func TestLibraryTypesFromRunningHosts(t *testing.T) {
	logs := &logRecorder{}
	m := &Manager{
		runtimes: map[string]*runtimeState{
			"musicvideo": {host: &stubHost{
				name: "musicvideo",
				libraryType: &librarytype.Descriptor{
					Type:       "music_video",
					Name:       "Music Videos",
					Namespace:  "plugin.musicvideo@1",
					Extensions: []string{".mp4", ".mkv"},
				},
			}},
			"broken": {host: &stubHost{name: "broken"}},
			"plain":  {host: plainHost{Host: &stubHost{name: "plain"}}},
			"shadow": {host: &stubHost{name: "shadow", libraryType: &librarytype.Descriptor{Type: "movie"}}},
		},
		hooks: managerHooks{logf: logs.logf},
	}
	got := m.LibraryTypes(context.Background())
	if len(got) != 1 {
		t.Fatalf("LibraryTypes() = %+v, want one descriptor", got)
	}
	d := got[0]
	if d.Type != "music_video" || d.ContentType != "music_video" || d.EntityType != "music_video" {
		t.Errorf("defaults not applied: %+v", d)
	}
	if d.Name != "Music Videos" || d.Namespace != "plugin.musicvideo@1" {
		t.Errorf("descriptor fields changed: %+v", d)
	}
	if logs.all() == "" {
		t.Error("expected a log line for the broken plugin")
	}
	// A second call serves the cached descriptor.
	if again := m.LibraryTypes(context.Background()); len(again) != 1 || again[0].Type != "music_video" {
		t.Fatalf("cached LibraryTypes() = %+v", again)
	}
}
