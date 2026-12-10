// Package config reads and edits config.yaml and config.runtime.yaml.
//
// A package is a named install recipe: a script (or apt sugar), who runs it,
// what it needs first, and how to tell it is already installed. config.yaml is
// the source of truth and the only file a build installs from.
// config.runtime.yaml accumulates drift from runtime operations; Diff compares
// the two and the user decides what to do with the differences.
//
// Each top-level key of config.yaml (packages, skills, workspaces, proxies,
// rules) has its own reader and editor, and editors keep every other key and
// every comment.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/ossyrian/tau/internal/name"
)

// File names inside the config directory (normally ~/.tau).
const (
	BaseFile    = "config.yaml"
	RuntimeFile = "config.runtime.yaml"
)

// Valid values for Package.As.
const (
	AsRoot = "root"
	AsUser = "user"
)

var aptPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.+:_-]*$`)

// Config is config.yaml and, when it exists, config.runtime.yaml.
type Config struct {
	Dir     string
	Base    *Layer
	Runtime *Layer
}

// Package is one install recipe.
type Package struct {
	// Script holds shell scripts run in order. Mutually exclusive with Apt.
	Script []string
	// Apt holds apt package names. Sugar for an apt-get install script.
	Apt []string
	// As is AsRoot or AsUser. Empty means AsRoot.
	As string
	// Needs names packages that must be installed first.
	Needs []string
	// Check is a command; exit 0 means the package is already installed.
	Check string
	// Env is baked into the image as ENV.
	Env map[string]string
	// Vars are exported to the script as environment variables.
	Vars map[string]string
}

// Layer is the packages of one parsed file.
type Layer struct {
	// Names lists the packages in declaration order.
	Names    []string
	Packages map[string]Package
}

func newLayer() *Layer { return &Layer{Packages: map[string]Package{}} }

// Entry is a resolved package, ready to install.
type Entry struct {
	Name string
	Package
}

// readFile reads the file at path. A missing file gives no data, exists false
// and mode 0644.
func readFile(path string) (data []byte, mode os.FileMode, exists bool, err error) {
	data, err = os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0o644, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, 0, false, err
	}
	return data, info.Mode().Perm(), true, nil
}

// readLayer parses the packages of the file at path; a missing file has none.
func readLayer(path string) (layer *Layer, data []byte, mode os.FileMode, exists bool, err error) {
	data, mode, exists, err = readFile(path)
	if err != nil {
		return nil, nil, 0, false, err
	}
	layer, err = Parse(path, data)
	return layer, data, mode, exists, err
}

// Load reads the config directory. Missing files count as empty.
func Load(dir string) (*Config, error) {
	c := &Config{Dir: dir}
	base, _, _, _, err := readLayer(filepath.Join(dir, BaseFile))
	if err != nil {
		return nil, err
	}
	runtime, _, _, exists, err := readLayer(filepath.Join(dir, RuntimeFile))
	if err != nil {
		return nil, err
	}
	c.Base = base
	if exists {
		c.Runtime = runtime
	}
	return c, nil
}

// Resolve returns the ordered install plan for config.yaml. Drift in the
// runtime file only takes effect after the user resolves it into config.yaml.
func (c *Config) Resolve() ([]Entry, error) { return Resolve(c.Base) }

// Resolve turns a layer into an install plan: each package comes after
// everything it needs, and otherwise in declaration order.
func Resolve(l *Layer) ([]Entry, error) {
	defs := map[string]Package{}
	for _, n := range l.Names {
		p := l.Packages[n]
		if p.As == "" {
			p.As = AsRoot
		}
		if err := p.validate(); err != nil {
			return nil, fmt.Errorf("package %q: %w", n, err)
		}
		defs[n] = p
	}
	for _, n := range l.Names {
		for _, need := range defs[n].Needs {
			if _, ok := defs[need]; !ok {
				return nil, fmt.Errorf("package %q needs %q, which is not defined in config or catalog", n, need)
			}
		}
	}
	return sortByNeeds(l.Names, defs)
}

func (p Package) validate() error {
	hasScript, hasApt := len(p.Script) > 0, len(p.Apt) > 0
	switch {
	case hasScript && hasApt:
		return errors.New("set script or apt, not both")
	case !hasScript && !hasApt:
		return errors.New("has no script or apt, and is not in the catalog")
	case slices.Contains(p.Script, ""):
		return errors.New("script has an empty entry")
	case p.As != AsRoot && p.As != AsUser:
		return fmt.Errorf("as must be %q or %q, got %q", AsRoot, AsUser, p.As)
	case hasApt && p.As == AsUser:
		return errors.New("apt installs need as: root")
	}
	for _, a := range p.Apt {
		if !aptPattern.MatchString(a) {
			return fmt.Errorf("invalid apt package name %q", a)
		}
	}
	for _, n := range p.Needs {
		if !name.Package.MatchString(n) {
			return fmt.Errorf("invalid package name %q in needs", n)
		}
	}
	if err := checkKeys("env", p.Env); err != nil {
		return err
	}
	return checkKeys("vars", p.Vars)
}

func checkKeys(field string, m map[string]string) error {
	for k := range m {
		if !name.Var.MatchString(k) {
			return fmt.Errorf("invalid %s name %q", field, k)
		}
	}
	return nil
}

// Validate checks an entry that did not come from Resolve: a safe name and a
// valid definition.
func (e Entry) Validate() error {
	if !name.Package.MatchString(e.Name) {
		return fmt.Errorf("invalid package name %q", e.Name)
	}
	return e.Package.validate()
}

// sortByNeeds orders names depth-first in declaration order, dependencies first.
func sortByNeeds(declared []string, defs map[string]Package) ([]Entry, error) {
	done := map[string]bool{}
	var out []Entry
	var stack []string
	var visit func(n string) error
	visit = func(n string) error {
		if done[n] {
			return nil
		}
		if i := slices.Index(stack, n); i >= 0 {
			return fmt.Errorf("dependency cycle: %s", strings.Join(append(stack[i:], n), " -> "))
		}
		stack = append(stack, n)
		for _, need := range defs[n].Needs {
			if err := visit(need); err != nil {
				return err
			}
		}
		stack = stack[:len(stack)-1]
		done[n] = true
		out = append(out, Entry{Name: n, Package: defs[n]})
		return nil
	}
	for _, n := range declared {
		if err := visit(n); err != nil {
			return nil, err
		}
	}
	return out, nil
}
