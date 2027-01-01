package imvdbplugin

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/librarytype"
	"github.com/rafaelvieiras/my-media-db/internal/provider/imvdb"
	"github.com/rafaelvieiras/my-media-db/internal/provider/pluginwire"
)

func TestDescriptorNamespaceAndLabels(t *testing.T) {
	h := NewHandler(nil)
	d, err := h.Describe(context.Background())
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}
	if d.Type != "music_video" || d.ContentType != "music_video" || d.EntityType != "music_video" {
		t.Errorf("descriptor = %+v", d)
	}
	if d.Namespace != Namespace || Namespace != "plugin.imvdb@1" {
		t.Errorf("namespace = %q", d.Namespace)
	}
	if d.Labels["pt-BR"] == "" {
		t.Errorf("missing pt-BR label: %+v", d.Labels)
	}
}

func TestClassifyBothLayouts(t *testing.T) {
	h := NewHandler(nil)
	files := []librarytype.FileFact{
		{
			Path: "ABBA - Mamma Mia (1975)/ABBA - Mamma Mia (1975) - 1080p.mkv",
			Name: "ABBA - Mamma Mia (1975) - 1080p",
			Dir:  "ABBA - Mamma Mia (1975)",
		},
		{
			Path:     "ABBA - Mamma Mia (1975)/ABBA - Mamma Mia (1975) - 720p.mp4",
			Name:     "ABBA - Mamma Mia (1975) - 720p",
			Dir:      "ABBA - Mamma Mia (1975)",
			Siblings: []string{"ABBA - Mamma Mia (1975) - 1080p", "ABBA - Mamma Mia (1975) - 720p"},
		},
		{
			Path:     "Loose/Queen - Bohemian Rhapsody (1975) [imvdb-42].mp4",
			Name:     "Queen - Bohemian Rhapsody (1975) [imvdb-42]",
			Dir:      "Loose",
			Siblings: []string{"Queen - Bohemian Rhapsody (1975) [imvdb-42]", "Other - Song (1999)"},
		},
		{
			Path:     "Loose/Other - Song (1999).mkv",
			Name:     "Other - Song (1999)",
			Dir:      "Loose",
			Siblings: []string{"Queen - Bohemian Rhapsody (1975) [imvdb-42]", "Other - Song (1999)"},
		},
	}
	items, err := h.Classify(context.Background(), files)
	if err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if len(items) != len(files) {
		t.Fatalf("items = %d, want %d", len(items), len(files))
	}
	// Folder-per-clip: both versions share the folder group key and parsed folder metadata.
	if items[0].GroupKey != "ABBA - Mamma Mia (1975)" || items[1].GroupKey != items[0].GroupKey {
		t.Errorf("folder group keys = %q / %q", items[0].GroupKey, items[1].GroupKey)
	}
	if items[0].Artist != "ABBA" || items[0].Title != "Mamma Mia" || items[0].Year != "1975" {
		t.Errorf("folder classification = %+v", items[0])
	}
	if items[0].Confidence != 70 {
		t.Errorf("folder confidence = %v, want 70", items[0].Confidence)
	}
	// Loose clip with an embedded IMVDb id gets confidence 100 and the external id.
	if items[2].Confidence != 100 || items[2].ExternalIDs["imvdb"] != "42" {
		t.Errorf("embedded id classification = %+v", items[2])
	}
	// Distinct loose clips remain separate.
	if items[3].GroupKey == items[2].GroupKey {
		t.Errorf("distinct loose clips grouped together: %q", items[2].GroupKey)
	}
}

func TestClassifyGroupsVersionsOfSamePrefixInGenericFolder(t *testing.T) {
	h := NewHandler(nil)
	files := []librarytype.FileFact{
		{Path: "Clips/ABBA - Mamma Mia (1975) - 1080p.mkv", Name: "ABBA - Mamma Mia (1975) - 1080p", Dir: "Clips", Siblings: []string{"ABBA - Mamma Mia (1975) - 1080p", "ABBA - Mamma Mia (1975) - 720p", "Other - Song (1990)"}},
		{Path: "Clips/ABBA - Mamma Mia (1975) - 720p.mkv", Name: "ABBA - Mamma Mia (1975) - 720p", Dir: "Clips", Siblings: []string{"ABBA - Mamma Mia (1975) - 1080p", "ABBA - Mamma Mia (1975) - 720p", "Other - Song (1990)"}},
		{Path: "Clips/Other - Song (1990).mkv", Name: "Other - Song (1990)", Dir: "Clips", Siblings: []string{"ABBA - Mamma Mia (1975) - 1080p", "ABBA - Mamma Mia (1975) - 720p", "Other - Song (1990)"}},
	}
	items, err := h.Classify(context.Background(), files)
	if err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if items[0].GroupKey != items[1].GroupKey {
		t.Errorf("same-prefix versions not grouped: %q vs %q", items[0].GroupKey, items[1].GroupKey)
	}
	if items[2].GroupKey == items[0].GroupKey {
		t.Errorf("other clip merged into version group: %q", items[2].GroupKey)
	}
}

func TestConfigureValidationAndLiveConfig(t *testing.T) {
	h := NewHandler(imvdb.New(imvdb.Credencial{}, nil, ""))
	if err := h.Configure(json.RawMessage(`{}`)); err == nil {
		t.Fatal("Configure({}) should fail")
	}
	if err := h.Configure(json.RawMessage(`{"api_key":null}`)); err == nil {
		t.Fatal("null api_key should fail")
	}
	if err := h.Configure(json.RawMessage(`{"api_key":""}`)); err != nil {
		t.Fatalf("explicit empty api_key should be accepted: %v", err)
	}
	if err := h.Configure(json.RawMessage(`{"api_key":"secret"}`)); err != nil {
		t.Fatalf("Configure secret: %v", err)
	}
	raw, err := h.Handle(context.Background(), pluginwire.MethodLibraryTypeDescribe, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("describe via handler: %v", err)
	}
	desc, ok := raw.(librarytype.Descriptor)
	if !ok || desc.Type != "music_video" {
		t.Errorf("describe result = %#v", raw)
	}
	params, _ := json.Marshal(pluginwire.LibraryTypeClassifyParams{Files: []librarytype.FileFact{{Path: "a.mp4", Name: "A - B", Dir: ""}}})
	res, err := h.Handle(context.Background(), pluginwire.MethodLibraryTypeClassify, params)
	if err != nil {
		t.Fatalf("classify via handler: %v", err)
	}
	if out, ok := res.(pluginwire.LibraryTypeClassifyResult); !ok || len(out.Items) != 1 {
		t.Errorf("classify result = %#v", res)
	}
}
