package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustLoad(t *testing.T, dir string) *Config {
	t.Helper()
	c, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return c
}

func TestLoadResolvesFromBaseOnly(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "config.yaml"), "packages:\n  a: {script: sa}\n")
	c := mustLoad(t, dir)
	if c.Runtime != nil {
		t.Error("Runtime should be nil when config.runtime.yaml does not exist")
	}
	got, err := c.Resolve()
	if err != nil || !reflect.DeepEqual(names(got), []string{"a"}) {
		t.Errorf("got %v, %v", names(got), err)
	}
}

func TestLoadErrorNamesTheFile(t *testing.T) {
	for _, file := range []string{"config.yaml", "config.runtime.yaml"} {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, file), "packages:\n  x:\n    bogus: 1\n")
		_, err := Load(dir)
		if err == nil || !strings.Contains(err.Error(), filepath.Join(dir, file)) {
			t.Errorf("%s: want error naming the full path, got %v", file, err)
		}
	}
}
