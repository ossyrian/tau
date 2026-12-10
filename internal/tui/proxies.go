package tui

import (
	"bytes"
	"fmt"
	"path"
	"slices"

	bkey "charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/ossyrian/tau/internal/config"
	"github.com/ossyrian/tau/internal/proxy"
	"github.com/ossyrian/tau/internal/tau"
	"gopkg.in/yaml.v3"
)

type proxiesLoadedMsg struct {
	profile string
	proxies config.Proxies
	err     error
}

type proxyVarsMsg struct {
	name    string
	profile string
	vars    []proxyVar
	err     error
}

type proxyVar = proxy.Var

// proxiesSection is two panes: the proxies as a table, and the selected one's
// definition as YAML. Enter opens a proxy's variables in place of the table.
type proxiesSection struct {
	prof    *tau.Profile
	profile string

	*master
	proxies config.Proxies
	err     error
	loaded  bool
	open    string // the proxy whose variables are shown; "" for the table
	vars    *varEditor
}

func newProxies(prof *tau.Profile) section {
	p := &proxiesSection{
		prof: prof, vars: newVarEditor(),
		master: newMaster(true, "PROFILE", "NAME", "COMMAND", "ACTIVE", "SEES AGENT FILES", "PROGRAM PATH"),
	}
	p.vars.set = func(key, value string) tea.Cmd {
		name := p.open
		return run("saving "+key, func() (string, error) {
			return "saved " + key + " (in use now)", prof.Proxies.SetVar(name, key, value)
		})
	}
	p.vars.remove = func(key string) tea.Cmd {
		name := p.open
		return confirm(fmt.Sprintf("Delete %s from %s?", key, name), func() tea.Cmd {
			return run("deleting "+key, func() (string, error) {
				_, err := prof.Proxies.UnsetVar(name, key)
				return "deleted " + key + " (in use now)", err
			})
		})
	}
	p.master.load = func(name string) func() string {
		d, ok := p.proxies.Defs[name]
		return func() string {
			if !ok {
				return ""
			}
			return definition(name, d)
		}
	}
	return p
}

func (p *proxiesSection) Name() string { return "proxies" }

func (p *proxiesSection) Panes() int {
	if p.open != "" {
		return 1
	}
	return p.master.Panes()
}

func (p *proxiesSection) Focus(pane int) { p.master.Focus(pane); p.vars.Focus(pane) }

func (p *proxiesSection) PaneAt(y int) int {
	if p.open != "" {
		return 0
	}
	return p.master.PaneAt(y)
}

func (p *proxiesSection) Capturing() bool {
	if p.open != "" {
		return p.vars.Capturing()
	}
	return p.master.Capturing()
}

func (p *proxiesSection) Keys() []bkey.Binding {
	if p.open != "" {
		if p.vars.Capturing() {
			return p.vars.Keys()
		}
		return append(p.vars.Keys(), binding("esc", "esc", "back"))
	}
	keys := p.master.Keys()
	if p.master.Capturing() {
		return keys
	}
	return append([]bkey.Binding{
		binding("t", "t/space", "toggle"), binding("enter", "enter", "variables"),
		binding("r", "r", "reload"), binding("R", "R", "refresh"),
	}, keys...)
}

func (p *proxiesSection) Enter() tea.Cmd {
	p.vars.Hide() // secrets are hidden again every time the section opens
	return p.load()
}

func (p *proxiesSection) load() tea.Cmd {
	prof := p.prof
	return func() tea.Msg {
		c, err := prof.Proxies.Proxies()
		return proxiesLoadedMsg{prof.Name, c, err}
	}
}

func (p *proxiesSection) loadVars() tea.Cmd {
	prof, name := p.prof, p.open
	return func() tea.Msg {
		v, err := prof.Proxies.Vars(name)
		return proxyVarsMsg{name, prof.Name, v, err}
	}
}

// programPath is the absolute path, in the container, of the file a proxy runs.
func programPath(d config.Proxy) string {
	if d.SystemBinary != "" {
		return d.SystemBinary
	}
	return path.Join(proxy.PackagePrefix(d.Package), d.Binary)
}

// onOff marks whether a proxy is active: ● yes, ○ no.
func onOff(b bool) string {
	if b {
		return "● yes"
	}
	return "○ no"
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func (p *proxiesSection) setData(m proxiesLoadedMsg) {
	p.err, p.loaded, p.proxies, p.profile = m.err, true, m.proxies, m.profile
	p.master.Invalidate()
	on := map[string]bool{}
	for _, n := range p.proxies.Active {
		on[n] = true
	}
	var rows []pickerRow
	for _, n := range p.proxies.Names() {
		d := p.proxies.Defs[n]
		rows = append(rows, pickerRow{
			Key:    n,
			Cells:  []string{p.profile, n, d.AgentCommand, onOff(on[n]), yesNo(d.InAgentDirectory()), programPath(d)},
			Search: n + " " + d.AgentCommand, // by name and by the command the agent types
		})
	}
	p.master.pick.SetRows(rows)
}

func (p *proxiesSection) selected() (string, bool) {
	r, ok := p.master.pick.Selected()
	return r.Key, ok
}

func (p *proxiesSection) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case proxiesLoadedMsg:
		p.setData(msg)
		return nil
	case proxyVarsMsg:
		if msg.name != p.open {
			return nil
		}
		p.err = msg.err
		p.vars.Set(msg.profile, msg.vars)
		return nil
	case reloadMsg:
		if p.open != "" {
			return tea.Batch(p.load(), p.loadVars())
		}
		return p.load()
	case tea.MouseMsg:
		if p.open != "" {
			return p.vars.Mouse(msg)
		}
		return p.master.Update(msg)
	case tea.KeyPressMsg:
		if p.open != "" {
			return p.browseVars(msg)
		}
		if p.master.Capturing() {
			return p.master.Update(msg)
		}
		return p.browse(msg)
	}
	return nil
}

// browseVars handles a key on an open proxy's variables. esc leaves them,
// unless the editor has an input open.
func (p *proxiesSection) browseVars(msg tea.KeyPressMsg) tea.Cmd {
	if msg.String() == "esc" && !p.vars.Capturing() {
		p.open, p.err = "", nil
		p.vars.Hide()
		return nil
	}
	return p.vars.Update(msg)
}

func (p *proxiesSection) browse(msg tea.KeyPressMsg) tea.Cmd {
	name, ok := p.selected()
	switch msg.String() {
	case "t", "space":
		if !ok {
			return nil
		}
		on := !slices.Contains(p.proxies.Active, name)
		verb := "activating " + name
		if !on {
			verb = "deactivating " + name
		}
		return run(verb, func() (string, error) { return verb, p.prof.Proxies.SetActive(name, on) })
	case "enter":
		if !ok {
			return nil
		}
		p.open = name
		p.vars.Set(p.profile, nil)
		return p.loadVars()
	case "r":
		return run("reloading proxy servers", func() (string, error) {
			return "proxy servers reloaded", p.prof.Proxies.Reload()
		})
	case "R":
		if !ok {
			return nil
		}
		return run("refreshing "+name, func() (string, error) {
			return name + " refreshed", p.prof.Proxies.Refresh([]string{name})
		})
	}
	return p.master.Update(msg)
}

// definition is a proxy's config, as the YAML a person would write.
func definition(name string, d config.Proxy) string {
	def := map[string]any{"agent_command": d.AgentCommand}
	if d.SystemBinary != "" {
		def["system_binary"] = d.SystemBinary
	} else {
		def["package"], def["binary"] = d.Package, d.Binary
	}
	if d.Description != "" {
		def["description"] = d.Description
	}
	if d.RunsIn != "" {
		def["runs_in"] = d.RunsIn
	}
	if d.EnvFrom != "" {
		def["env_from"] = d.EnvFrom
	}
	if len(d.Deny) > 0 {
		def["deny"] = d.Deny
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(map[string]any{name: def}); err != nil {
		return err.Error()
	}
	return highlight("yaml", b.String())
}

func (p *proxiesSection) View(w, h int) string {
	if msg := stateMessage(p.err, p.loaded); msg != "" {
		return messagePane("proxies", w, h, p.master.on(0), msg)
	}
	if p.open != "" {
		return varsPane(p.open+" variables", w, h, p.vars, "")
	}
	if len(p.proxies.Defs) == 0 {
		return messagePane("proxies", w, h, p.master.on(0), "no proxies defined — define one under proxies.defs in the default profile's config.yaml")
	}
	name, _ := p.selected()
	return p.master.View(w, h, "proxies", name, p.master.Body())
}
