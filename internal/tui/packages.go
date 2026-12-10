package tui

import (
	"cmp"
	"errors"
	"strings"

	bkey "charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/ossyrian/tau/internal/config"
	"github.com/ossyrian/tau/internal/tau"
)

// Package states shown in the STATE column.
const (
	pkgOK      = "✓ ok"
	pkgChanged = "● changed"
	pkgAdded   = "+ added at runtime"
)

type packagesLoadedMsg struct {
	profile string
	cfg     *config.Config
	err     error
}

// packages is two panes: every package as a table, and the selected package's
// YAML below it. While a build runs, or after one, the lower pane shows its log.
type packages struct {
	prof   *tau.Profile
	status tau.Status

	cfg    *config.Config
	err    error
	loaded bool
	*master
	entries map[string]config.Package // base definitions by name
	added   map[string]config.Package // runtime-only definitions by name
	changed map[string]bool

	log     *syncBuffer
	showLog bool
}

func newPackages(prof *tau.Profile) section {
	p := &packages{
		prof: prof, log: &syncBuffer{},
		master: newMaster(true, "PROFILE", "NAME", "STATE", "INSTALL", "AS", "NEEDS"),
	}
	p.master.load = func(name string) func() string {
		cfg, changed, isAdded := p.cfg, p.changed[name], p.isAdded(name)
		pk, isEntry := p.entries[name]
		return func() string {
			switch {
			case changed:
				return highlight("yaml", driftYAML(cfg, name, false))
			case isAdded:
				return highlight("yaml", driftYAML(cfg, name, true))
			case isEntry:
				return highlight("yaml", packageYAML(pk))
			}
			return ""
		}
	}
	return p
}

func (p *packages) Name() string { return "packages" }

func (p *packages) Keys() []bkey.Binding {
	keys := p.master.Keys()
	if p.master.Capturing() {
		return keys
	}
	own := []bkey.Binding{binding("b", "b", "build"), binding("B", "B", "rebuild")}
	if p.drift() > 0 {
		own = append([]bkey.Binding{binding("a", "a", "accept"), binding("r", "r", "reject")}, own...)
	}
	if p.log.Len() > 0 {
		own = append(own, binding("o", "o", "build log"))
	}
	return append(own, keys...)
}

func (p *packages) drift() int {
	return len(p.status.Drift.RuntimeOnly) + len(p.status.Drift.Changed)
}

func (p *packages) Enter() tea.Cmd {
	prof := p.prof
	return func() tea.Msg {
		cfg, err := config.Load(prof.Dir)
		return packagesLoadedMsg{prof.Name, cfg, err}
	}
}

// installMethod says how a package is installed: "apt: x, y" or "script".
func installMethod(pk config.Package) string {
	if len(pk.Apt) > 0 {
		return "apt: " + strings.Join(pk.Apt, ", ")
	}
	return "script"
}

func asUser(pk config.Package) string {
	if pk.As == "" {
		return config.AsRoot
	}
	return pk.As
}

func (p *packages) setData(m packagesLoadedMsg) {
	p.cfg, p.err, p.loaded = m.cfg, m.err, true
	p.entries, p.added, p.changed = map[string]config.Package{}, map[string]config.Package{}, map[string]bool{}
	p.master.Invalidate()
	if m.err != nil {
		return
	}
	entries, err := m.cfg.Resolve()
	if err != nil {
		p.err = err
		return
	}
	diff := m.cfg.Diff()
	for _, n := range diff.Changed {
		p.changed[n] = true
	}
	var rows []pickerRow
	add := func(name, state string, pk config.Package) {
		rows = append(rows, pickerRow{
			Key:    name,
			Cells:  []string{m.profile, name, state, installMethod(pk), asUser(pk), strings.Join(pk.Needs, ", ")},
			Search: name + " " + installMethod(pk), // by name and by installation method
		})
	}
	for _, e := range entries {
		p.entries[e.Name] = e.Package
		state := pkgOK
		if p.changed[e.Name] {
			state = pkgChanged
		}
		add(e.Name, state, e.Package)
	}
	for _, n := range diff.RuntimeOnly {
		pk := m.cfg.Runtime.Packages[n]
		p.added[n] = pk
		add(n, pkgAdded, pk)
	}
	p.master.pick.SetRows(rows)
}

func (p *packages) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case statusMsg:
		p.status = tau.Status(msg)
	case packagesLoadedMsg:
		p.setData(msg)
	case reloadMsg:
		return p.Enter()
	case tea.MouseMsg:
		return p.master.Update(msg)
	case tea.KeyPressMsg:
		return p.key(msg)
	}
	return nil
}

func (p *packages) key(msg tea.KeyPressMsg) tea.Cmd {
	if p.master.Capturing() {
		return p.master.Update(msg)
	}
	switch msg.String() {
	case "a":
		return p.decide(true)
	case "r":
		return p.decide(false)
	case "b":
		return p.startBuild(false)
	case "B":
		return ask("Rebuild the image from scratch without the cache? This is slow.", func() tea.Cmd {
			return p.startBuild(true)
		})
	case "o":
		p.showLog = !p.showLog && p.log.Len() > 0
		return nil
	}
	before := p.selectedName()
	cmd := p.master.Update(msg)
	if p.selectedName() != before {
		p.showLog = false // moving to another package leaves the log
	}
	return cmd
}

func (p *packages) selectedName() string {
	r, _ := p.master.pick.Selected()
	return r.Key
}

// decide accepts or rejects the drift of the selected package. A decision
// changes the files, so the screen reloads from disk afterwards.
func (p *packages) decide(accept bool) tea.Cmd {
	name := p.selectedName()
	_, runtimeOnly := p.added[name]
	if name == "" || (!runtimeOnly && !p.changed[name]) {
		return nil
	}
	verb := "rejected"
	if accept {
		verb = "accepted"
	}
	return run(verb+" "+name, func() (string, error) {
		cfg, err := config.Load(p.prof.Dir)
		if err != nil {
			return "", err
		}
		if err := cfg.Apply(name, actionFor(runtimeOnly, accept)); err != nil {
			return "", err
		}
		if _, err := cfg.Settle(); err != nil {
			return "", err
		}
		return verb + " " + name, nil
	})
}

func (p *packages) startBuild(noCache bool) tea.Cmd {
	if p.drift() > 0 {
		return func() tea.Msg {
			return doneMsg{err: errBuildWithDrift}
		}
	}
	p.log, p.showLog = &syncBuffer{}, true
	log := p.log
	return run("building the image", func() (string, error) {
		if err := p.prof.Tau.Build(noCache, log); err != nil {
			return "", err
		}
		return "image built", nil
	})
}

var errBuildWithDrift = errors.New("resolve the changes first (a to accept, r to reject): a build would drop what the agent installed")

// detailText is the YAML of the selected package, or the build log.
func (p *packages) detailText() (title, text string) {
	if p.showLog {
		return "build log", cleanLog(p.log.String())
	}
	name := p.selectedName()
	_, isEntry := p.entries[name]
	switch {
	case p.changed[name]:
		return name + " (changed)", p.master.Body()
	case p.isAdded(name):
		return name + " (added at runtime)", p.master.Body()
	case isEntry:
		return name, p.master.Body()
	}
	return "package", ""
}

func (p *packages) isAdded(name string) bool {
	_, ok := p.added[name]
	return ok
}

// packageYAML is a package as YAML, with a note when it is empty.
func packageYAML(pk config.Package) string {
	return cmp.Or(pk.YAML(), "# empty: uses the catalog definition\n")
}

// driftYAML shows a package that differs between the files: both versions, or
// the runtime one alone when the agent added it.
func driftYAML(cfg *config.Config, name string, runtimeOnly bool) string {
	runtime := "# config.runtime.yaml\n" + packageYAML(cfg.Runtime.Packages[name])
	if runtimeOnly {
		return runtime
	}
	return "# config.yaml\n" + packageYAML(cfg.Base.Packages[name]) + "\n" + runtime
}

func (p *packages) View(w, h int) string {
	if msg := stateMessage(p.err, p.loaded); msg != "" {
		return messagePane("packages", w, h, p.master.on(0), msg)
	}
	if len(p.entries)+len(p.added) == 0 {
		return messagePane("packages", w, h, p.master.on(0), "no packages — add some to config.yaml")
	}
	title, text := p.detailText()
	return p.master.View(w, h, "packages", title, text)
}
