package localfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigDirMigratesLegacyDirectory(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, legacyDirName)
	nested := filepath.Join(legacy, "stock-details")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "trades.json"), []byte(`[{"code":"601288"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "shared.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := configDirIn(base)
	if err != nil {
		t.Fatalf("configDirIn: %v", err)
	}
	want := filepath.Join(base, appDirName)
	if got != want {
		t.Fatalf("dir = %q, want %q", got, want)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy dir still exists: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(want, "trades.json"))
	if err != nil || string(data) != `[{"code":"601288"}]` {
		t.Fatalf("migrated trades.json = %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(want, "stock-details", "shared.json")); err != nil {
		t.Fatalf("migrated nested cache missing: %v", err)
	}
}

func TestConfigDirKeepsExistingTarget(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, legacyDirName)
	target := filepath.Join(base, appDirName)
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "settings.json"), []byte(`old`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "settings.json"), []byte(`new`), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := configDirIn(base)
	if err != nil {
		t.Fatalf("configDirIn: %v", err)
	}
	if got != target {
		t.Fatalf("dir = %q, want %q", got, target)
	}
	data, err := os.ReadFile(filepath.Join(target, "settings.json"))
	if err != nil || string(data) != "new" {
		t.Fatalf("target settings.json = %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(legacy, "settings.json")); err != nil {
		t.Fatalf("legacy file was touched unexpectedly: %v", err)
	}
}

func TestConfigDirFreshAndNonDirLegacy(t *testing.T) {
	fresh := t.TempDir()
	got, err := configDirIn(fresh)
	if err != nil {
		t.Fatalf("fresh configDirIn: %v", err)
	}
	if got != filepath.Join(fresh, appDirName) {
		t.Fatalf("fresh dir = %q", got)
	}
	if _, err := os.Stat(got); !os.IsNotExist(err) {
		t.Fatalf("fresh install should not create dir eagerly: %v", err)
	}

	withFile := t.TempDir()
	legacyFile := filepath.Join(withFile, legacyDirName)
	if err := os.WriteFile(legacyFile, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = configDirIn(withFile)
	if err != nil {
		t.Fatalf("non-dir legacy configDirIn: %v", err)
	}
	if got != filepath.Join(withFile, appDirName) {
		t.Fatalf("dir = %q", got)
	}
	if _, err := os.Stat(legacyFile); err != nil {
		t.Fatalf("non-dir legacy file should remain untouched: %v", err)
	}
}
