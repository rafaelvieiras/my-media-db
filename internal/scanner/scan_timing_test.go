package scanner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/library"
)

// failingLibraryGetter is a LibraryGetter that always fails Obter, so tests can
// exercise the early-return path of Executar before the scan pipeline runs.
type failingLibraryGetter struct {
	err error
}

func (g failingLibraryGetter) Obter(context.Context, string) (library.Source, error) {
	return library.Source{}, g.err
}

// captureScanLog replaces the standard log output for the duration of the test
// and returns the buffer where the scan log lines are written.
func captureScanLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prevOut := log.Writer()
	prevFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return &buf
}

// injectWallClock installs a deterministic clock on the Manager that advances
// by step on every call, so the duration logged at the end of Executar is
// deterministic without touching package-level state.
func injectWallClock(m *Manager, step time.Duration) {
	base := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	var calls int
	m.wallClock = func() time.Time {
		ts := base.Add(time.Duration(calls) * step)
		calls++
		return ts
	}
}

// scanTimingLine returns the single "scan finished" log line from out.
func scanTimingLine(t *testing.T, out string) string {
	t.Helper()
	var found []string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "scanner: scan finished ") {
			found = append(found, line)
		}
	}
	if len(found) != 1 {
		t.Fatalf("got %d scan timing lines, want exactly 1:\n%s", len(found), out)
	}
	return found[0]
}

// TestExecutarLogsScanDurationForSource proves the timing line of a successful
// scan carries the source id/path, wall duration, result and problem count.
func TestExecutarLogsScanDurationForSource(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	folder := filepath.Join(root, "Filme (2020) [tmdbid-1]")
	escrever(t, filepath.Join(folder, "Filme (2020) [tmdbid-1] - 1080p.mkv"))

	m := managerFake(t, d)
	src := criarSource(t, d, root)
	m.ConfigurarLibrary(libraryGetterFake{source: src})

	injectWallClock(m, 1500*time.Millisecond)
	buf := captureScanLog(t)

	msg, err := m.Executar(context.Background(), src.ID, TriggerManual, progressoNoOp)
	if err != nil {
		t.Fatalf("Executar: %v", err)
	}
	if msg != "" {
		t.Fatalf("Executar message = %q, want empty", msg)
	}

	line := scanTimingLine(t, buf.String())
	for _, want := range []string{
		fmt.Sprintf("source_id=%q", src.ID),
		fmt.Sprintf("path=%q", src.Path),
		"duration=1.5s",
		"result=ok",
		"problems=0",
		`error=""`,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("timing line missing %q: %s", want, line)
		}
	}
}

// TestExecutarLogsScanDurationOnError proves the timing line is also written
// when the scan fails, carrying result=error and the error text.
func TestExecutarLogsScanDurationOnError(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	m := managerFake(t, d)
	src := criarSource(t, d, root)
	m.ConfigurarLibrary(libraryGetterFake{source: src})
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}

	injectWallClock(m, 250*time.Millisecond)
	buf := captureScanLog(t)

	if _, err := m.Executar(context.Background(), src.ID, TriggerManual, progressoNoOp); err == nil {
		t.Fatal("Executar returned nil error for an unreachable source")
	}

	line := scanTimingLine(t, buf.String())
	for _, want := range []string{
		fmt.Sprintf("source_id=%q", src.ID),
		fmt.Sprintf("path=%q", src.Path),
		"duration=250ms",
		"result=error",
		"problems=0",
		`error="stat `,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("timing line missing %q: %s", want, line)
		}
	}
}

// TestExecutarLogsScanDurationWithoutLibraryGetter proves the early return when
// no LibraryGetter is configured still logs the timing line: the source id
// falls back to refID, path is empty, and the result is error.
func TestExecutarLogsScanDurationWithoutLibraryGetter(t *testing.T) {
	d := abrirDB(t)
	m := managerFake(t, d)
	const refID = "source-without-getter"

	injectWallClock(m, 125*time.Millisecond)
	buf := captureScanLog(t)

	if _, err := m.Executar(context.Background(), refID, TriggerManual, progressoNoOp); err == nil {
		t.Fatal("Executar returned nil error when the library getter is nil")
	}

	line := scanTimingLine(t, buf.String())
	for _, want := range []string{
		fmt.Sprintf("source_id=%q", refID),
		`path=""`,
		"duration=125ms",
		"result=error",
		"problems=0",
		`error="scanner: library getter não configurado (ConfigurarLibrary)"`,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("timing line missing %q: %s", want, line)
		}
	}
}

// TestExecutarLogsScanDurationWhenLibraryLookupFails proves the early return
// when library.Obter fails still logs the timing line with refID as source id,
// an empty path, result=error and the lookup error.
func TestExecutarLogsScanDurationWhenLibraryLookupFails(t *testing.T) {
	d := abrirDB(t)
	m := managerFake(t, d)
	const refID = "missing-source"
	wantErr := errors.New("library source lookup failed")
	m.ConfigurarLibrary(failingLibraryGetter{err: wantErr})

	injectWallClock(m, 75*time.Millisecond)
	buf := captureScanLog(t)

	if _, err := m.Executar(context.Background(), refID, TriggerManual, progressoNoOp); !errors.Is(err, wantErr) {
		t.Fatalf("Executar err = %v, want %v", err, wantErr)
	}

	line := scanTimingLine(t, buf.String())
	for _, want := range []string{
		fmt.Sprintf("source_id=%q", refID),
		`path=""`,
		"duration=75ms",
		"result=error",
		"problems=0",
		`error="library source lookup failed"`,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("timing line missing %q: %s", want, line)
		}
	}
}
