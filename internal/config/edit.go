package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// editRoot parses data, applies fn to the top-level mapping, and encodes the
// result. Comments, key order and other top-level keys are kept. Empty or
// comment-only input keeps its leading comments, which the decoder drops.
func editRoot(data []byte, fn func(root *yaml.Node) error) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if doc.Kind == 0 {
		buf.Write(prefixComments(data))
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{mapping()}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("top level must be a mapping")
	}
	if err := fn(root); err != nil {
		return nil, err
	}
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// editSection applies fn to the mapping under key in the config.yaml in dir
// and writes the file back. A missing or empty key becomes an empty mapping.
func editSection(dir, key string, fn func(sec *yaml.Node) error) error {
	path := filepath.Join(dir, BaseFile)
	data, mode, _, err := readFile(path)
	if err != nil {
		return err
	}
	out, err := editRoot(data, func(root *yaml.Node) error {
		sec, err := ensureMapping(root, key)
		if err != nil {
			return err
		}
		return fn(sec)
	})
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return writeAtomic(path, out, mode)
}

// ensureMapping returns the mapping under key in m, creating it when the key
// is missing or empty.
func ensureMapping(m *yaml.Node, key string) (*yaml.Node, error) {
	sec := findKey(m, key)
	switch {
	case sec == nil:
		sec = mapping()
		m.Content = append(m.Content, scalar(key), sec)
	case isNull(sec) || (sec.Kind == yaml.MappingNode && len(sec.Content) == 0):
		*sec = *mapping()
	case sec.Kind != yaml.MappingNode:
		return nil, fmt.Errorf("%s must be a mapping", key)
	}
	return sec, nil
}

// setKey sets key in the mapping m to val, keeping the key's position and
// comments when it already exists.
func setKey(m *yaml.Node, key string, val *yaml.Node) {
	i := keyIndex(m, key)
	if i < 0 {
		m.Content = append(m.Content, scalar(key), val)
		return
	}
	old := m.Content[i+1]
	val.HeadComment, val.LineComment, val.FootComment = old.HeadComment, old.LineComment, old.FootComment
	m.Content[i+1] = val
}

// deleteKey removes key from the mapping m and reports whether it was there.
func deleteKey(m *yaml.Node, key string) bool {
	i := keyIndex(m, key)
	if i >= 0 {
		m.Content = slices.Delete(m.Content, i, i+2)
	}
	return i >= 0
}

func keyIndex(m *yaml.Node, key string) int {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func findKey(m *yaml.Node, key string) *yaml.Node {
	if i := keyIndex(m, key); i >= 0 {
		return m.Content[i+1]
	}
	return nil
}

// rejectUnknownKeys fails when the mapping under section holds a key not in
// allowed. A typo in a security setting must not be ignored.
func rejectUnknownKeys(data []byte, section string, allowed ...string) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || len(doc.Content) == 0 {
		return err
	}
	sec := findKey(doc.Content[0], section)
	if sec == nil || sec.Kind != yaml.MappingNode {
		return nil
	}
	var bad []string
	for i := 0; i < len(sec.Content); i += 2 {
		if k := sec.Content[i].Value; !slices.Contains(allowed, k) {
			bad = append(bad, k)
		}
	}
	if len(bad) == 0 {
		return nil
	}
	slices.Sort(bad)
	return fmt.Errorf("%s has unknown key %s (allowed: %s)", section, strings.Join(bad, ", "), strings.Join(allowed, ", "))
}

// prefixComments returns the leading comment and blank lines of data.
func prefixComments(data []byte) []byte {
	var keep []byte
	for _, line := range bytes.SplitAfter(data, []byte("\n")) {
		if t := bytes.TrimSpace(line); len(t) > 0 && t[0] != '#' {
			break
		}
		keep = append(keep, line...)
	}
	if len(keep) > 0 && !bytes.HasSuffix(keep, []byte("\n")) {
		keep = append(keep, '\n')
	}
	return keep
}

func mapping() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} }

func scalar(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
}

// str builds a string node. yaml.v3 picks a literal block for multi-line text
// and quotes text that YAML would read as another type; text a block cannot
// hold unchanged is forced into double quotes.
func str(s string) *yaml.Node {
	n := scalar(s)
	if needsDoubleQuotes(s) {
		n.Style = yaml.DoubleQuotedStyle
	}
	return n
}

// needsDoubleQuotes reports text that block scalars cannot hold unchanged:
// carriage returns and other control characters, a leading space or blank line
// (the block indent is guessed from the first line), or trailing spaces on a line.
func needsDoubleQuotes(s string) bool {
	if strings.ContainsFunc(s, func(r rune) bool { return r != '\n' && r != '\t' && (r < 0x20 || r == 0x7f) }) {
		return true
	}
	if !strings.Contains(s, "\n") {
		return false
	}
	if s[0] == '\n' || s[0] == ' ' || s[0] == '\t' {
		return true
	}
	for line := range strings.SplitSeq(s, "\n") {
		if strings.HasSuffix(line, " ") || strings.HasSuffix(line, "\t") {
			return true
		}
	}
	return false
}

func list(vals []string) *yaml.Node {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, v := range vals {
		seq.Content = append(seq.Content, str(v))
	}
	if len(vals) == 0 {
		seq.Style = yaml.FlowStyle
	}
	return seq
}

func strOrList(vals []string) *yaml.Node {
	if len(vals) == 1 {
		return str(vals[0])
	}
	return list(vals)
}

func strMap(m map[string]string) *yaml.Node {
	n := mapping()
	for _, k := range slices.Sorted(maps.Keys(m)) {
		n.Content = append(n.Content, scalar(k), str(m[k]))
	}
	return n
}

func packageNode(p Package) *yaml.Node {
	n := mapping()
	add := func(key string, val *yaml.Node) { n.Content = append(n.Content, scalar(key), val) }
	if len(p.Script) > 0 {
		add("script", strOrList(p.Script))
	}
	if len(p.Apt) > 0 {
		add("apt", strOrList(p.Apt))
	}
	if p.As != "" {
		add("as", str(p.As))
	}
	if len(p.Needs) > 0 {
		add("needs", strOrList(p.Needs))
	}
	if p.Check != "" {
		add("check", str(p.Check))
	}
	if len(p.Env) > 0 {
		add("env", strMap(p.Env))
	}
	if len(p.Vars) > 0 {
		add("vars", strMap(p.Vars))
	}
	if len(n.Content) == 0 {
		n.Style = yaml.FlowStyle
	}
	return n
}

// YAML renders the package as the YAML block that would appear under its name,
// for showing to the user.
func (p Package) YAML() string {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	enc.Encode(packageNode(p))
	enc.Close()
	if s := buf.String(); s != "{}\n" {
		return s
	}
	return ""
}

// writeAtomic replaces path with data via a temp file in the same directory.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tau-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), mode)
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
