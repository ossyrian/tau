package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"gopkg.in/yaml.v3"
)

// Diff is the drift between config.yaml (the source of truth) and
// config.runtime.yaml (what accumulated at runtime). It compares parsed
// packages, so comments, key order and equivalent spellings do not count.
type Diff struct {
	// RuntimeOnly lists packages in the runtime file that config.yaml lacks,
	// in runtime-file order. These are drift the user must resolve.
	RuntimeOnly []string
	// Changed lists packages in both files whose definitions differ, in
	// runtime-file order. These are drift the user must resolve.
	Changed []string
	// BaseOnly lists packages in config.yaml that the runtime file lacks, in
	// config.yaml order. These are intended, not drift: the next build adds them.
	BaseOnly []string
}

// NeedsResolution reports whether the runtime file holds drift the user has to
// decide about. BaseOnly alone never does.
func (d Diff) NeedsResolution() bool { return len(d.RuntimeOnly) > 0 || len(d.Changed) > 0 }

// Undecided lists the packages that need a decision.
func (d Diff) Undecided() []string { return slices.Concat(d.RuntimeOnly, d.Changed) }

// Compare diffs the runtime layer against the baseline. A nil runtime layer
// means no runtime file exists, so there is no drift.
func Compare(base, runtime *Layer) Diff {
	var d Diff
	if runtime == nil {
		return d
	}
	for _, n := range runtime.Names {
		b, ok := base.Packages[n]
		switch {
		case !ok:
			d.RuntimeOnly = append(d.RuntimeOnly, n)
		case !equivalent(b, runtime.Packages[n]):
			d.Changed = append(d.Changed, n)
		}
	}
	for _, n := range base.Names {
		if _, ok := runtime.Packages[n]; !ok {
			d.BaseOnly = append(d.BaseOnly, n)
		}
	}
	return d
}

// Diff compares the runtime file against config.yaml.
func (c *Config) Diff() Diff { return Compare(c.Base, c.Runtime) }

// equivalent reports whether two packages mean the same thing: an unset "as"
// equals "root", and nil equals empty for lists and maps.
func equivalent(a, b Package) bool { return reflect.DeepEqual(normalize(a), normalize(b)) }

func normalize(p Package) Package {
	if p.As == "" {
		p.As = AsRoot
	}
	for _, l := range []*[]string{&p.Script, &p.Apt, &p.Needs} {
		if len(*l) == 0 {
			*l = nil
		}
	}
	for _, m := range []*map[string]string{&p.Env, &p.Vars} {
		if len(*m) == 0 {
			*m = nil
		}
	}
	return p
}

// Action resolves one item of drift between config.yaml and config.runtime.yaml.
type Action string

const (
	// Promote copies a runtime-only package into config.yaml.
	Promote Action = "promote"
	// Discard removes a runtime-only package from the runtime file.
	Discard Action = "discard"
	// Adopt replaces a package's definition in config.yaml with the runtime one.
	Adopt Action = "adopt"
	// Revert replaces a package's definition in the runtime file with the one in config.yaml.
	Revert Action = "revert"
)

// ErrNotApplicable means the action does not fit the package's current drift
// (or there is no drift to resolve). Nothing was changed.
var ErrNotApplicable = errors.New("action not applicable")

// file is one config file as read from disk.
type file struct {
	path   string
	data   []byte
	mode   os.FileMode
	exists bool
	layer  *Layer
}

func (c *Config) read(name string) (file, error) {
	f := file{path: filepath.Join(c.Dir, name)}
	var err error
	f.layer, f.data, f.mode, f.exists, err = readLayer(f.path)
	return f, err
}

func (c *Config) readBoth() (base, runtime file, err error) {
	if base, err = c.read(BaseFile); err != nil {
		return file{}, file{}, err
	}
	runtime, err = c.read(RuntimeFile)
	return base, runtime, err
}

// Apply resolves the drift on one package. It re-reads both files from disk,
// checks that the action fits what is there, and changes exactly one file:
// Promote and Adopt edit config.yaml, Discard and Revert edit
// config.runtime.yaml. Comments and order are kept. A new config.yaml must
// still resolve, and a runtime package that another runtime package needs
// cannot be discarded.
func (c *Config) Apply(pkg string, action Action) error {
	base, rt, err := c.readBoth()
	if err != nil {
		return err
	}
	if !rt.exists {
		return fmt.Errorf("%w: %s does not exist", ErrNotApplicable, rt.path)
	}
	d := Compare(base.layer, rt.layer)
	runtimeOnly, changed := slices.Contains(d.RuntimeOnly, pkg), slices.Contains(d.Changed, pkg)
	switch action {
	case Promote, Discard:
		if !runtimeOnly {
			return fmt.Errorf("%w: %q is not a runtime-only package", ErrNotApplicable, pkg)
		}
	case Adopt, Revert:
		if !changed {
			return fmt.Errorf("%w: %q has no changed definition", ErrNotApplicable, pkg)
		}
	default:
		return fmt.Errorf("%w: unknown action %q", ErrNotApplicable, action)
	}
	switch action {
	case Promote, Adopt:
		return c.write(base, pkg, rt.layer.Packages[pkg], true)
	case Discard:
		for _, other := range rt.layer.Names {
			if other != pkg && slices.Contains(rt.layer.Packages[other].Needs, pkg) {
				return fmt.Errorf("cannot discard %q: %q needs it", pkg, other)
			}
		}
		return c.write(rt, pkg, Package{}, false)
	}
	return c.write(rt, pkg, base.layer.Packages[pkg], true)
}

// write sets (or, with set false, deletes) one package in f and writes it.
// A new config.yaml must parse, hold the package unchanged and resolve.
func (c *Config) write(f file, pkg string, p Package, set bool) error {
	out, err := editRoot(f.data, func(root *yaml.Node) error {
		pkgs, err := ensureMapping(root, "packages")
		if err != nil {
			return err
		}
		if set {
			setKey(pkgs, pkg, packageNode(p))
		} else if !deleteKey(pkgs, pkg) {
			return fmt.Errorf("package %q not found", pkg)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("%s: %w", f.path, err)
	}
	written, err := Parse(f.path, out)
	if err != nil {
		return fmt.Errorf("refusing to write %s: result does not parse: %w", f.path, err)
	}
	isBase := filepath.Base(f.path) == BaseFile
	if isBase && !equivalent(written.Packages[pkg], p) {
		return fmt.Errorf("refusing to write %s: %q would not read back unchanged", f.path, pkg)
	}
	if isBase {
		if _, err := Resolve(written); err != nil {
			return err
		}
	}
	if err := writeAtomic(f.path, out, f.mode); err != nil {
		return err
	}
	if isBase {
		c.Base = written
	} else {
		c.Runtime = written
	}
	return nil
}

// Settle deletes config.runtime.yaml when it holds no drift, so the next
// runtime edit starts from a fresh copy of config.yaml, and reports whether
// it did. Packages that exist only in config.yaml do not count as drift.
func (c *Config) Settle() (bool, error) {
	base, rt, err := c.readBoth()
	if err != nil || !rt.exists || Compare(base.layer, rt.layer).NeedsResolution() {
		return false, err
	}
	if err := os.Remove(rt.path); err != nil {
		return false, err
	}
	c.Base, c.Runtime = base.layer, nil
	return true, nil
}
