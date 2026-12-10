package config

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ossyrian/tau/internal/name"
	"gopkg.in/yaml.v3"
)

// Workspace modes.
const (
	// WorkspaceIsolated gives a profile its own /workspace.
	WorkspaceIsolated = "isolated"
	// WorkspaceShared mounts the default profile's workspace, so profiles
	// that choose it see the same projects.
	WorkspaceShared = "shared"
)

// Workspaces is the "workspaces" section of config.yaml.
//
//	workspaces:
//	  mode: shared             # or isolated (the default)
//	  live:                    # real directories bind-mounted into the workspace
//	    myproject: ~/dev/myproject
//
// The default profile owns the shared workspace, so its own mode changes nothing.
// A live entry mounts the host directory at <workspace>/<name>: the agent and
// the user then edit the same files.
type Workspaces struct {
	Mode string
	// Live maps a name to a host directory, written as an absolute path or as
	// "~/..." (expanded when the container starts).
	Live map[string]string
}

// LiveNames lists the live workspaces in name order.
func (w Workspaces) LiveNames() []string { return slices.Sorted(maps.Keys(w.Live)) }

// CheckWorkspaceName fails unless n is one safe path component.
func CheckWorkspaceName(n string) error {
	if !name.File.MatchString(n) {
		return fmt.Errorf("workspace name %q must be letters, digits, '.', '_', '-', starting with a letter or digit", n)
	}
	return nil
}

func checkLive(n, src string) error {
	if err := CheckWorkspaceName(n); err != nil {
		return err
	}
	if src == "" {
		return fmt.Errorf("workspace %q has no source directory", n)
	}
	if !filepath.IsAbs(src) && src != "~" && !strings.HasPrefix(src, "~/") {
		return fmt.Errorf("workspace %q: source %q must be an absolute path or start with ~/", n, src)
	}
	return nil
}

// ExpandHome turns a leading "~" into home. Nothing else is expanded.
func ExpandHome(p, home string) string {
	switch {
	case p == "~":
		return home
	case strings.HasPrefix(p, "~/"):
		return filepath.Join(home, p[2:])
	}
	return p
}

func checkMode(mode string) error {
	if mode != WorkspaceIsolated && mode != WorkspaceShared {
		return fmt.Errorf("workspaces.mode %q must be %q or %q", mode, WorkspaceShared, WorkspaceIsolated)
	}
	return nil
}

// workspacesDoc is named because YAML errors print the type.
type workspacesDoc struct {
	Workspaces *struct {
		Mode string            `yaml:"mode"`
		Live map[string]string `yaml:"live"`
	} `yaml:"workspaces"`
}

// LoadWorkspaces reads the workspaces section of config.yaml in dir. A
// missing file, section or mode gives WorkspaceIsolated.
func LoadWorkspaces(dir string) (Workspaces, error) {
	var doc workspacesDoc
	path, data, err := readSections(dir, &doc)
	if err != nil {
		return Workspaces{}, err
	}
	out := Workspaces{Mode: WorkspaceIsolated, Live: map[string]string{}}
	if doc.Workspaces == nil {
		return out, nil
	}
	if err := rejectUnknownKeys(data, "workspaces", "mode", "live"); err != nil {
		return Workspaces{}, fmt.Errorf("%s: %w", path, err)
	}
	for n, src := range doc.Workspaces.Live {
		if err := checkLive(n, src); err != nil {
			return Workspaces{}, fmt.Errorf("%s: workspaces.live: %w", path, err)
		}
	}
	if len(doc.Workspaces.Live) > 0 {
		out.Live = doc.Workspaces.Live
	}
	if m := doc.Workspaces.Mode; m != "" {
		if err := checkMode(m); err != nil {
			return Workspaces{}, fmt.Errorf("%s: %w", path, err)
		}
		out.Mode = m
	}
	return out, nil
}

// SaveWorkspaceMode writes workspaces.mode in the config.yaml in dir.
func SaveWorkspaceMode(dir, mode string) error {
	if err := checkMode(mode); err != nil {
		return err
	}
	return editSection(dir, "workspaces", func(sec *yaml.Node) error {
		setKey(sec, "mode", str(mode))
		return nil
	})
}

// AddLive records a live workspace in the config.yaml in dir. An existing entry
// of the same name is replaced.
func AddLive(dir, n, src string) error {
	if err := checkLive(n, src); err != nil {
		return err
	}
	return editSection(dir, "workspaces", func(sec *yaml.Node) error {
		live, err := ensureMapping(sec, "live")
		if err != nil {
			return fmt.Errorf("workspaces.%w", err)
		}
		setKey(live, n, str(src))
		return nil
	})
}

// RemoveLive deletes a live workspace from the config.yaml in dir and reports
// whether it was there.
func RemoveLive(dir, n string) (bool, error) {
	removed := false
	err := editSection(dir, "workspaces", func(sec *yaml.Node) error {
		live := findKey(sec, "live")
		if live == nil || live.Kind != yaml.MappingNode {
			return nil
		}
		removed = deleteKey(live, n)
		if len(live.Content) == 0 {
			live.Style = yaml.FlowStyle
		}
		return nil
	})
	return removed, err
}
