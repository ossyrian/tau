package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRulesIsEmptyWhenNotSet(t *testing.T) {
	for name, body := range map[string]string{
		"no file":    "",
		"no key":     "packages: {}\n",
		"null value": "rules:\n",
	} {
		dir := t.TempDir()
		if body != "" {
			os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(body), 0o644)
		}
		if got, err := LoadRules(dir); err != nil || got != "" {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
}

func TestLoadRulesReturnsThePath(t *testing.T) {
	dir := writeBase(t, "rules: ~/dev/skills/rules\n")
	if got, err := LoadRules(dir); err != nil || got != "~/dev/skills/rules" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestLoadRulesRejectsBadShapes(t *testing.T) {
	for _, body := range []string{"rules: [a]\n", "rules: {path: a}\n", "rules: ''\n", "rules: [a"} {
		dir := writeBase(t, body)
		if _, err := LoadRules(dir); err == nil {
			t.Errorf("accepted %q", body)
		} else if !strings.Contains(err.Error(), "config.yaml") {
			t.Errorf("error does not name the file: %v", err)
		}
	}
}
