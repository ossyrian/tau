package proxy

import (
	"fmt"
	"path"

	"maps"
	"slices"

	"github.com/ossyrian/tau/internal/config"
	"github.com/ossyrian/tau/internal/profile"
)

// Member is one profile as the proxy servers see it.
type Member struct {
	Profile profile.Profile
	// Active names the proxies the profile may call.
	Active []string
	// Workspace is where the profile's agent works.
	Workspace profile.Workspace
}

// Host works out what to tell the servers. It runs on the host.
type Host struct {
	Proxies config.Proxies
	Members []Member
	Secrets *Secrets
}

// Used lists, in order, the proxies at least one profile has chosen. Only
// these get a server, so a proxy nobody uses holds no secrets in memory.
func (h Host) Used() []string {
	seen := map[string]bool{}
	for _, m := range h.Members {
		for _, n := range m.Active {
			if _, ok := h.Proxies.Defs[n]; ok {
				seen[n] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// Check makes sure every defined proxy has a uid of its own. The config
// already checked that each name works as a user name and that each package
// is declared.
func (h Host) Check() error { return CheckUIDs(h.Proxies.Names()) }

// WorkspaceGroups lists, in order, the groups the proxy's user must be in: one
// per workspace of a profile that chose the proxy, if it runs in the agent's
// directory. A hook the agent leaves in a repo runs as this user, so it must
// reach no workspace of a profile that did not choose the proxy.
func (h Host) WorkspaceGroups(name string) []string {
	if !h.Proxies.Defs[name].InAgentDirectory() {
		return nil
	}
	var out []string
	for _, m := range h.Members {
		if slices.Contains(m.Active, name) && !slices.Contains(out, m.Workspace.Group) {
			out = append(out, m.Workspace.Group)
		}
	}
	slices.Sort(out)
	return out
}

// Bootstrap builds the document for one proxy's server: the proxy with its
// secrets, and which uid may call it. With mint, the proxy's env_from runs and
// its result is sent as the minted credentials. Without it Minted stays nil,
// which tells a running server to keep the credentials it holds.
func (h Host) Bootstrap(name string, mint bool) (Config, error) {
	def, ok := h.Proxies.Defs[name]
	if !ok {
		return Config{}, fmt.Errorf("no proxy %q", name)
	}
	spec, err := h.spec(name, def, mint)
	if err != nil {
		return Config{}, err
	}
	b := Config{Proxies: map[string]Spec{name: spec}, Users: map[int][]string{}, Roots: map[int][]string{}}
	for _, m := range h.Members {
		if !slices.Contains(m.Active, name) {
			continue
		}
		b.Users[m.Profile.UID] = []string{name}
		if def.InAgentDirectory() {
			b.Roots[m.Profile.UID] = []string{m.Workspace.Dir}
		}
	}
	return b, nil
}

func (h Host) spec(name string, def config.Proxy, mint bool) (Spec, error) {
	stored, err := h.Secrets.Vars(name)
	if err != nil {
		return Spec{}, fmt.Errorf("proxy %q: %w", name, err)
	}
	s := Spec{
		AgentCommand: def.AgentCommand, Description: def.Description, Deny: def.Deny,
		InWorkspace: def.InAgentDirectory(), Env: envMap(stored),
	}
	s.Exec = ProgramPath(def)
	if def.Package != "" {
		s.Path = path.Join(PackagePrefix(def.Package), "bin") + ":" + ServerPath
	}
	if mint {
		minted, err := h.Secrets.Mint(def.EnvFrom)
		if err != nil {
			return Spec{}, fmt.Errorf("proxy %q: %w", name, err)
		}
		s.Minted = envMap(minted)
	}
	return s, nil
}

// ProgramPath is the absolute path, in the container, of the file a proxy runs.
func ProgramPath(d config.Proxy) string {
	if d.SystemBinary != "" {
		return d.SystemBinary
	}
	return path.Join(PackagePrefix(d.Package), d.Binary)
}

// Commands lists, once each, the commands the agent types. Each gets a shim.
func (h Host) Commands() []string {
	seen := map[string]bool{}
	for _, d := range h.Proxies.Defs {
		seen[d.AgentCommand] = true
	}
	return slices.Sorted(maps.Keys(seen))
}

// ShimScript is the script that stands in for a command in the agent's PATH.
// It passes its arguments through untouched.
func ShimScript(command string) string {
	return "#!/bin/sh\nexec tau-proxy call " + command + " -- \"$@\"\n"
}
