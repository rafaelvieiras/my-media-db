package pluginmgr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/pluginapi"
)

func TestParseManifestValidAndCanonical(t *testing.T) {
	raw := encodeManifest(t, baseManifest("alpha"))
	manifest, err := parseManifest(raw, "alpha")
	if err != nil {
		t.Fatalf("parseManifest: %v", err)
	}
	if manifest.Schema != 1 || manifest.ID != "alpha" || manifest.Protocol != 1 {
		t.Fatalf("unexpected manifest header: %+v", manifest)
	}
	if manifest.Name != "Plugin alpha" || manifest.Version != "1.0.0" {
		t.Fatalf("unexpected metadata: %+v", manifest)
	}
	if len(manifest.Capabilities) != 1 || manifest.Capabilities[0] != "collection" {
		t.Fatalf("capabilities = %v", manifest.Capabilities)
	}
	if len(manifest.Permissions) != 2 || len(manifest.Config) != 2 {
		t.Fatalf("permissions/config not preserved: %+v", manifest)
	}
	first, err := manifest.canonicalJSON()
	if err != nil {
		t.Fatalf("canonicalJSON: %v", err)
	}
	// A reformatted file with the same content produces the same canonical JSON.
	reformatted := []byte(strings.ReplaceAll(string(raw), "  ", " "))
	again, err := parseManifest(reformatted, "alpha")
	if err != nil {
		t.Fatalf("parseManifest reformatted: %v", err)
	}
	second, err := again.canonicalJSON()
	if err != nil {
		t.Fatalf("canonicalJSON again: %v", err)
	}
	if first != second {
		t.Fatalf("canonical JSON not stable:\nfirst:  %s\nsecond: %s", first, second)
	}
	// Canonical JSON explicitly includes normalized empty slices.
	minimal := `{"schema":1,"id":"beta","name":"b","description":"d","version":"1","protocol":1,"binary":"run"}`
	parsedMinimal, err := parseManifest([]byte(minimal), "beta")
	if err != nil {
		t.Fatalf("parseManifest minimal: %v", err)
	}
	canonical, err := parsedMinimal.canonicalJSON()
	if err != nil {
		t.Fatalf("canonicalJSON minimal: %v", err)
	}
	for _, want := range []string{`"capabilities":[]`, `"permissions":[]`, `"config":[]`} {
		if !strings.Contains(canonical, want) {
			t.Errorf("canonical minimal missing %s: %s", want, canonical)
		}
	}
	if strings.Contains(canonical, `"args"`) {
		t.Errorf("canonical minimal unexpectedly includes args: %s", canonical)
	}
}

func TestParseManifestAllTypesAndOptions(t *testing.T) {
	manifest := map[string]any{
		"schema":   1,
		"id":       "alltypes",
		"name":     "All types",
		"version":  "1.0.0",
		"protocol": 1,
		"binary":   "plugin",
		"permissions": []map[string]any{
			{"name": "secrets", "description": "secrets"},
		},
		"config": []map[string]any{
			{"name": "text", "label": "Text", "type": "text", "required": true},
			{"name": "secret", "label": "Secret", "type": "secret"},
			{"name": "select", "label": "Select", "type": "select", "options": []map[string]any{{"value": "a", "label": "A"}}},
			{"name": "bool", "label": "Bool", "type": "bool"},
			{"name": "number", "label": "Number", "type": "number"},
			{"name": "multi", "label": "Multi", "type": "multi", "options": []map[string]any{{"value": "x", "label": "X"}}},
		},
	}
	if _, err := parseManifest(encodeManifest(t, manifest), "alltypes"); err != nil {
		t.Fatalf("valid manifest with all field types rejected: %v", err)
	}
}

func TestParseManifestInvalidCases(t *testing.T) {
	cases := []struct {
		name    string
		dir     string
		raw     []byte
		mutate  func(map[string]any)
		wantSub string
	}{
		{
			name: "invalid json",
			dir:  "alpha",
			raw:  []byte(`{"schema":`),
		},
		{
			name: "wrong schema",
			dir:  "alpha",
			mutate: func(m map[string]any) {
				m["schema"] = 2
			},
		},
		{
			name: "missing schema",
			dir:  "alpha",
			mutate: func(m map[string]any) {
				delete(m, "schema")
			},
		},
		{
			name: "invalid slug uppercase",
			dir:  "Alpha",
			mutate: func(m map[string]any) {
				m["id"] = "Alpha"
			},
		},
		{
			name: "invalid slug starting with underscore",
			dir:  "_alpha",
			mutate: func(m map[string]any) {
				m["id"] = "_alpha"
			},
		},
		{
			name: "slug too long",
			dir:  strings.Repeat("a", 65),
			mutate: func(m map[string]any) {
				m["id"] = strings.Repeat("a", 65)
			},
		},
		{
			name: "id mismatch directory",
			dir:  "beta",
			mutate: func(m map[string]any) {
				m["id"] = "alpha"
			},
		},
		{
			name: "reserved builtin id",
			dir:  "tmdb",
			mutate: func(m map[string]any) {
				m["id"] = "tmdb"
			},
		},
		{
			name: "wrong protocol",
			dir:  "alpha",
			mutate: func(m map[string]any) {
				m["protocol"] = 2
			},
		},
		{
			name: "missing protocol",
			dir:  "alpha",
			mutate: func(m map[string]any) {
				delete(m, "protocol")
			},
		},
		{
			name:    "empty binary",
			dir:     "alpha",
			mutate:  func(m map[string]any) { m["binary"] = "" },
			wantSub: "binary",
		},
		{
			name:    "absolute binary",
			dir:     "alpha",
			mutate:  func(m map[string]any) { m["binary"] = "/bin/true" },
			wantSub: "binary",
		},
		{
			name:    "binary escapes with dotdot",
			dir:     "alpha",
			mutate:  func(m map[string]any) { m["binary"] = "../outside" },
			wantSub: "binary",
		},
		{
			name:    "binary escapes nested",
			dir:     "alpha",
			mutate:  func(m map[string]any) { m["binary"] = "bin/../../outside" },
			wantSub: "binary",
		},
		{
			name:    "binary dot",
			dir:     "alpha",
			mutate:  func(m map[string]any) { m["binary"] = "." },
			wantSub: "binary",
		},
		{
			name:    "binary backslash",
			dir:     "alpha",
			mutate:  func(m map[string]any) { m["binary"] = `bin\plugin` },
			wantSub: "binary",
		},
		{
			name:    "unknown capability",
			dir:     "alpha",
			mutate:  func(m map[string]any) { m["capabilities"] = []string{"future"} },
			wantSub: "capability",
		},
		{
			name:    "duplicate capability",
			dir:     "alpha",
			mutate:  func(m map[string]any) { m["capabilities"] = []string{"series", "series"} },
			wantSub: "duplicate capability",
		},
		{
			name:    "unknown permission",
			dir:     "alpha",
			mutate:  func(m map[string]any) { m["permissions"] = []map[string]any{{"name": "root", "description": "x"}} },
			wantSub: "permission",
		},
		{
			name: "duplicate permission",
			dir:  "alpha",
			mutate: func(m map[string]any) {
				m["permissions"] = []map[string]any{
					{"name": "network", "description": "a"},
					{"name": "network", "description": "b"},
				}
			},
			wantSub: "duplicate permission",
		},
		{
			name: "empty config field name",
			dir:  "alpha",
			mutate: func(m map[string]any) {
				m["config"] = []map[string]any{{"name": "", "label": "x", "type": "text"}}
			},
			wantSub: "field",
		},
		{
			name: "duplicate config field",
			dir:  "alpha",
			mutate: func(m map[string]any) {
				m["config"] = []map[string]any{
					{"name": "dup", "label": "A", "type": "text"},
					{"name": "dup", "label": "B", "type": "text"},
				}
			},
			wantSub: "duplicate config field",
		},
		{
			name: "unknown config type",
			dir:  "alpha",
			mutate: func(m map[string]any) {
				m["config"] = []map[string]any{{"name": "x", "label": "X", "type": "date"}}
			},
			wantSub: "unknown type",
		},
		{
			name: "select without options",
			dir:  "alpha",
			mutate: func(m map[string]any) {
				m["config"] = []map[string]any{{"name": "x", "label": "X", "type": "select"}}
			},
			wantSub: "requires options",
		},
		{
			name: "multi without options",
			dir:  "alpha",
			mutate: func(m map[string]any) {
				m["config"] = []map[string]any{{"name": "x", "label": "X", "type": "multi", "options": []map[string]any{}}}
			},
			wantSub: "requires options",
		},
		{
			name: "secret without secrets permission",
			dir:  "alpha",
			mutate: func(m map[string]any) {
				m["permissions"] = []map[string]any{{"name": "network", "description": "net"}}
				m["config"] = []map[string]any{{"name": "token", "label": "Token", "type": "secret"}}
			},
			wantSub: "secrets",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := tc.raw
			if raw == nil {
				payload := baseManifest(tc.dir)
				if tc.mutate != nil {
					tc.mutate(payload)
				}
				raw = encodeManifest(t, payload)
			}
			_, err := parseManifest(raw, tc.dir)
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !errors.Is(err, pluginapi.ErrInvalid) {
				t.Errorf("error %v does not wrap pluginapi.ErrInvalid", err)
			}
			if tc.wantSub != "" && !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantSub)) {
				t.Errorf("error %q does not mention %q", err, tc.wantSub)
			}
		})
	}
}

func TestParseManifestReservedIDs(t *testing.T) {
	for _, id := range []string{"tmdb", "tvdb", "fanarttv", "imvdb", "musicbrainz", "acoustid"} {
		t.Run(id, func(t *testing.T) {
			payload := baseManifest(id)
			_, err := parseManifest(encodeManifest(t, payload), id)
			if err == nil {
				t.Fatalf("parseManifest(%q) succeeded, want reserved id error", id)
			}
			if !errors.Is(err, pluginapi.ErrInvalid) {
				t.Errorf("error %v does not wrap pluginapi.ErrInvalid", err)
			}
			if !strings.Contains(strings.ToLower(err.Error()), "reserved") {
				t.Errorf("error %q does not mention reserved", err)
			}
		})
	}
}

func TestResolveBinary(t *testing.T) {
	root := t.TempDir()
	pluginDir := filepath.Join(root, "alpha")
	if err := os.MkdirAll(filepath.Join(pluginDir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(pluginDir, "bin", "plugin")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := resolveBinary(pluginDir, "bin/plugin")
	if err != nil {
		t.Fatalf("resolveBinary valid: %v", err)
	}
	if !filepath.IsAbs(got) {
		t.Errorf("resolved path %q is not absolute", got)
	}

	if _, err := resolveBinary(pluginDir, "bin/missing"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing binary error = %v, want os.ErrNotExist", err)
	}

	if err := os.WriteFile(filepath.Join(pluginDir, "bin", "notexec"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(pluginDir, "bin", "notexec"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveBinary(pluginDir, "bin/notexec"); err == nil || !strings.Contains(err.Error(), "executable") {
		t.Errorf("non-executable binary error = %v", err)
	}

	if err := os.MkdirAll(filepath.Join(pluginDir, "bin", "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveBinary(pluginDir, "bin/dir"); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Errorf("directory binary error = %v", err)
	}

	outside := filepath.Join(root, "outside")
	if err := os.WriteFile(outside, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(pluginDir, "bin", "escape")); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveBinary(pluginDir, "bin/escape"); !errors.Is(err, errBinaryEscapes) {
		t.Errorf("symlink escape error = %v, want errBinaryEscapes", err)
	}

	if _, err := resolveBinary(pluginDir, "../outside"); !errors.Is(err, pluginapi.ErrInvalid) {
		t.Errorf("lexical escape error = %v, want ErrInvalid", err)
	}
}
