package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func runtimePath(dir string) string { return filepath.Join(dir, "config.runtime.yaml") }

// encode writes p under name the way every editor in this package does.
func encode(t *testing.T, name string, p Package) []byte {
	t.Helper()
	out, err := editRoot(nil, func(root *yaml.Node) error {
		pkgs, err := ensureMapping(root, "packages")
		if err == nil {
			setKey(pkgs, name, packageNode(p))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Values that YAML would read as another type, or that need special quoting or
// block-scalar handling, must come back byte-for-byte.
var awkwardStrings = []string{
	"plain", "multi\nline\n", "no trailing newline\nsecond", "\n\nstarts blank",
	"  leading spaces", "trailing spaces  ", "line with trailing space \nnext\n",
	"tab\tinside", "\ttab first", "# not a comment", "key: value", "- dash", "'single'",
	`"double"`, "unicode ✓ é 日本", "2.10", "1e3", "true", "yes", "null", "~", "007", "0x1F",
	"---", "...", "a: b\n  c", `back\slash`, "@at", "%pct", "!bang", "*star", "&amp",
	"{brace", "[bracket", "? q", "| pipe", "> fold", "\r\n", "cr\rinside", "   ",
}

func TestWrittenPackagesRoundTripAwkwardStrings(t *testing.T) {
	for _, s := range awkwardStrings {
		want := Package{
			Script: []string{s, "second"},
			Check:  s,
			Env:    map[string]string{"E": s},
			Vars:   map[string]string{"V": s},
		}
		l, err := Parse("x.yaml", encode(t, "p", want))
		if err != nil {
			t.Errorf("%q: %v", s, err)
			continue
		}
		if got := l.Packages["p"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%q:\n got %#v\nwant %#v", s, got, want)
		}
	}
}

func TestWrittenMultilineScriptIsAReadableBlock(t *testing.T) {
	text := string(encode(t, "p", Package{Script: []string{"set -e\ncurl -fsSL \"$url\" | tar xz\n"}}))
	if !strings.Contains(text, "script: |\n") || !strings.Contains(text, "      curl -fsSL \"$url\" | tar xz\n") {
		t.Errorf("want a literal block with the script lines readable:\n%s", text)
	}
}

func TestWritesLeaveNoTempFiles(t *testing.T) {
	dir, c := setup(t, "packages:\n  a: {script: sa}\n", "packages:\n  a: {script: sa}\n  b: {script: sb}\n")
	if err := c.Apply("b", Promote); err != nil {
		t.Fatal(err)
	}
	c.Apply("b", Promote)
	entries, _ := os.ReadDir(dir)
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !reflect.DeepEqual(got, []string{"config.runtime.yaml", "config.yaml"}) {
		t.Errorf("unexpected files: %v", got)
	}
}
