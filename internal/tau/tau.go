// Package tau wires one tau home: its profiles, the container and the image
// they share, and each profile's sessions, skills, proxies and workspace. The
// command line and the interactive interface both act through it.
package tau

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ossyrian/tau/internal/build"
	"github.com/ossyrian/tau/internal/config"
	"github.com/ossyrian/tau/internal/container"
	"github.com/ossyrian/tau/internal/effort"
	"github.com/ossyrian/tau/internal/hostclip"
	"github.com/ossyrian/tau/internal/profile"
	"github.com/ossyrian/tau/internal/proxy"
	"github.com/ossyrian/tau/internal/session"
	"github.com/ossyrian/tau/internal/skills"
	"github.com/ossyrian/tau/internal/workspace"
)

// Docker runs the docker CLI.
type Docker interface {
	Output(args ...string) (string, error)
	Run(args ...string) error
	Exec(stdin io.Reader, args ...string) (string, error)
	WithStdin(args []string, text string, out io.Writer) error
}

// Options are the settings of one tau home.
type Options struct {
	// Home is the user's home on the host; TauHome holds the default profile
	// and profiles/.
	Home, TauHome string
	// User is the host user, who writes annotations and comments on efforts.
	User string
	// Repo is the tau checkout, with the Dockerfile and pi-config.
	Repo string
	// ContainerName and ImageTag name what tau runs and builds.
	ContainerName, ImageTag string
	// Ports are published on the host's loopback, as "8400-8409".
	Ports string
	// PiCmd is the command a new session runs.
	PiCmd  string
	Docker Docker
	// Stderr gets warnings, and the output of env_from commands.
	Stderr io.Writer
}

// Tau is one tau home.
type Tau struct {
	Options
	Profiles  profile.Set
	Container *container.Lifecycle
	Images    *build.Builder
	secrets   *proxy.Secrets
	mu        sync.Mutex
	open      map[string]*Profile
}

// Profile is one profile with the stores that act on it.
type Profile struct {
	profile.Profile
	Tau        *Tau
	Sessions   *session.Manager
	Skills     *skills.Store
	Proxies    *proxy.Store
	Workspaces *workspace.Store
	Efforts    *effort.Store
}

// Open wires the tau home that o describes. It reads nothing yet.
func Open(o Options) *Tau {
	t := &Tau{Options: o, Profiles: profile.Set{Root: o.TauHome}, open: map[string]*Profile{}}
	t.secrets = &proxy.Secrets{Dir: t.Profiles.SecretsDir(), Run: t.hostShell}
	t.Container = &container.Lifecycle{
		D:    o.Docker,
		Spec: container.Spec{Name: o.ContainerName, Image: o.ImageTag, Ports: o.Ports, Home: o.Home},
		Repo: o.Repo, Stderr: o.Stderr,
	}
	t.Images = &build.Builder{Repo: o.Repo, Tag: o.ImageTag, D: o.Docker}
	return t
}

// SetStderr sends warnings, and the output of env_from commands, to w from now
// on.
func (t *Tau) SetStderr(w io.Writer) {
	t.Stderr, t.Container.Stderr = w, w
}

// hostShell runs a command on the host and returns its stdout. It runs
// env_from, which the user wrote in their own config.yaml.
func (t *Tau) hostShell(cmd string) (string, error) {
	c := exec.Command("sh", "-c", cmd)
	c.Stderr = t.Stderr
	out, err := c.Output()
	return string(out), err
}

// Profile returns the named profile, which must exist. "" is the default.
func (t *Tau) Profile(name string) (*Profile, error) {
	p, err := t.Profiles.Select(name)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if open, ok := t.open[p.Name]; ok {
		return open, nil
	}
	host, ws, _ := workspaceOf(p)
	dest := ws.Dir
	if host == "" {
		def, _ := t.Profiles.Get(profile.Default)
		host = def.Workspace()
	}
	open := &Profile{
		Profile: p, Tau: t,
		Sessions: &session.Manager{
			D: t.Docker, Container: t.ContainerName, Profile: p.Name, User: p.User,
			PiCmd: t.PiCmd, Home: p.Home(), Workspace: agentDir(dest), EnvFile: p.EnvFile(),
			Rand: session.RandomName, Loc: time.Local,
			Clip: &hostclip.Bridge{Dir: filepath.Join(p.Share(), "clipboard"), Read: hostclip.Read},
		},
		Skills:  t.skills(p),
		Proxies: &proxy.Store{DefaultDir: t.Profiles.Root, Dir: p.Dir, Secrets: t.secrets, Servers: t},
		Workspaces: &workspace.Store{
			Dir: p.Dir, Root: host, Home: t.Home, Mount: agentDir(dest),
			Clone: workspace.CloneDir, Merge: workspace.MergeDir,
		},
		Efforts: &effort.Store{Dir: p.Efforts(), StateDir: p.EffortState(), Now: time.Now, User: t.User},
	}
	t.open[p.Name] = open
	return open, nil
}

func (t *Tau) skills(p profile.Profile) *skills.Store {
	return &skills.Store{Dir: p.Dir, Home: t.Home, Dest: skills.DestFor(p.Home()), Mounted: t.Container.Mounted}
}

// All opens every profile, the default first.
func (t *Tau) All() ([]*Profile, error) {
	list, err := t.Profiles.List()
	if err != nil {
		return nil, err
	}
	out := make([]*Profile, len(list))
	for i, p := range list {
		if out[i], err = t.Profile(p.Name); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// workspaceOf says where a profile's workspace comes from and where it is
// mounted. The default profile owns the shared workspace; another profile
// either uses it or has a workspace of its own. host is empty when the
// profile uses the shared workspace, which the default profile mounts.
func workspaceOf(p profile.Profile) (host string, ws profile.Workspace, err error) {
	w, err := config.LoadWorkspaces(p.Dir)
	if err != nil {
		return "", profile.Workspace{}, err
	}
	shared := p.Name != profile.Default && w.Mode == config.WorkspaceShared
	ws = p.WorkspaceFor(shared)
	if shared {
		return "", ws, nil
	}
	return p.Workspace(), ws, nil
}

// agentDir is where a workspace mounted at dest appears to the agent: anyone
// with the shared workspace sees it at /workspace, which links to it.
func agentDir(dest string) string {
	if dest == container.SharedWorkspace {
		return "/workspace"
	}
	return dest
}

// Start creates the container unless it is already running.
func (t *Tau) Start() (container.Outcome, error) {
	if t.Container.Running() {
		return container.AlreadyRunning, nil
	}
	return after(container.Started, t.create())
}

// after is the outcome when err is nil, else no outcome.
func after(o container.Outcome, err error) (container.Outcome, error) {
	if err != nil {
		return "", err
	}
	return o, nil
}

// Restart recreates the container if it is running.
func (t *Tau) Restart() (container.Outcome, error) {
	if !t.Container.Running() {
		return container.NotRunning, nil
	}
	return after(container.Restarted, t.create())
}

// Stop removes the container, and with it every session's effort.
func (t *Tau) Stop() (container.Outcome, error) {
	o, err := t.Container.Stop()
	if err != nil {
		return o, err
	}
	return o, t.clearEfforts()
}

// create resolves every profile's mounts first, so a broken config never
// removes a working container, then makes the container and starts the
// proxy servers. A container whose proxies failed stays: it is usable
// without them, and `tau proxies reload` retries.
func (t *Tau) create() error {
	members, err := t.members()
	if err != nil {
		return fmt.Errorf("profiles: %w", err)
	}
	for i, m := range members {
		mounts, warnings, err := t.skills(m.Profile).Mounts()
		if err != nil {
			return fmt.Errorf("skills (%s): %w", m.Profile.Name, err)
		}
		for _, w := range warnings {
			fmt.Fprintf(t.Stderr, "tau: %s\n", w)
		}
		members[i].Skills = mounts
	}
	def, err := t.Profiles.Get(profile.Default)
	if err != nil {
		return err
	}
	rules, err := config.LoadRules(def.Dir)
	if err != nil {
		return fmt.Errorf("rules: %w", err)
	}
	if err := t.Container.Create(members, config.ExpandHome(rules, t.Home)); err != nil {
		return err
	}
	if err := t.clearEfforts(); err != nil {
		return fmt.Errorf("efforts: %w", err)
	}
	if err := t.startProxies(); err != nil {
		return fmt.Errorf("container started, but the proxy servers did not: %w (tau proxies reload retries)", err)
	}
	return nil
}

// members lists every profile for `docker run`, with its workspace and live
// directories.
func (t *Tau) members() ([]container.Member, error) {
	profiles, err := t.Profiles.List()
	if err != nil {
		return nil, err
	}
	out := make([]container.Member, len(profiles))
	for i, p := range profiles {
		host, ws, err := workspaceOf(p)
		if err != nil {
			return nil, fmt.Errorf("profile %q: %w", p.Name, err)
		}
		w, err := config.LoadWorkspaces(p.Dir)
		if err != nil {
			return nil, fmt.Errorf("profile %q: %w", p.Name, err)
		}
		out[i] = container.Member{Profile: p, Workspace: host, WorkspaceDest: ws.Dir, Live: w.Live}
	}
	return out, nil
}

// supervisor builds the host side of the proxy servers from the current config.
func (t *Tau) supervisor() (*proxy.Supervisor, error) {
	def, err := t.Profiles.Get(profile.Default)
	if err != nil {
		return nil, err
	}
	defs, err := config.LoadProxies(def.Dir)
	if err != nil {
		return nil, err
	}
	profiles, err := t.Profiles.List()
	if err != nil {
		return nil, err
	}
	members := make([]proxy.Member, len(profiles))
	for i, p := range profiles {
		inherited := &defs
		if p.Name == profile.Default {
			inherited = nil
		}
		with, err := config.LoadProxiesWith(p.Dir, inherited)
		if err != nil {
			return nil, fmt.Errorf("profile %q: %w", p.Name, err)
		}
		_, ws, err := workspaceOf(p)
		if err != nil {
			return nil, fmt.Errorf("profile %q: %w", p.Name, err)
		}
		members[i] = proxy.Member{Profile: p, Active: with.Active, Workspace: ws}
	}
	return &proxy.Supervisor{
		D: t.Docker, Container: t.ContainerName,
		Host: proxy.Host{Proxies: defs, Members: members, Secrets: t.secrets},
	}, nil
}

func (t *Tau) startProxies() error {
	s, err := t.supervisor()
	if err != nil {
		return err
	}
	if err := s.InstallShims(); err != nil {
		return err
	}
	return s.Start()
}

// Reload sends stored variables and the profiles' choices to the running
// servers and refreshes the shims. It mints nothing.
func (t *Tau) Reload() error {
	s, err := t.supervisor()
	if err != nil {
		return err
	}
	if err := s.InstallShims(); err != nil {
		return err
	}
	return s.Reload()
}

// Refresh mints fresh credentials for the named proxies (all in use if none)
// and sends them to those servers only.
func (t *Tau) Refresh(names []string) error {
	s, err := t.supervisor()
	if err != nil {
		return err
	}
	return s.Refresh(names)
}

// Configs loads every profile's config, the default first: everything one
// image build covers.
func (t *Tau) Configs() ([]build.ProfileConfig, error) {
	profiles, err := t.Profiles.List()
	if err != nil {
		return nil, err
	}
	out := make([]build.ProfileConfig, len(profiles))
	for i, p := range profiles {
		c, err := config.Load(p.Dir)
		if err != nil {
			return nil, fmt.Errorf("profile %q: %w", p.Name, err)
		}
		out[i] = build.ProfileConfig{Profile: p, Config: c}
	}
	return out, nil
}

// DriftError means a profile's config.runtime.yaml holds changes nobody has
// decided on, so a build would drop a package the agent installed.
type DriftError struct {
	Profile string
	Names   []string
}

func (e *DriftError) Error() string {
	return "config.runtime.yaml differs from config.yaml" + where(e.Profile) + " (" + strings.Join(e.Names, ", ") + "): resolve the differences first"
}

// where names a profile other than the default, for a message.
func where(p string) string {
	if p == "" || p == profile.Default {
		return ""
	}
	return " in profile " + p
}

// Build builds the image from every profile's config.yaml. It refuses while
// any profile has drift that needs a decision.
func (t *Tau) Build(noCache bool, out io.Writer) error {
	cfgs, err := t.Configs()
	if err != nil {
		return err
	}
	for _, c := range cfgs {
		if d := c.Config.Diff(); d.NeedsResolution() {
			return &DriftError{Profile: c.Profile.Name, Names: d.Undecided()}
		}
	}
	plan, err := t.Images.Plan(cfgs)
	if err != nil {
		return err
	}
	return t.Images.Build(plan, noCache, out)
}

// Status is a snapshot of what the home screen and `tau status` show for one
// profile. Parts that could not be read are listed in Problems and left empty.
type Status struct {
	Container     container.State
	Image         build.ImageStatus
	Drift         config.Diff
	SkillsPending int
	Profile       string
	Problems      []string
}

// Status gathers the snapshot. It never fails as a whole.
func (p *Profile) Status() Status {
	st := Status{Profile: p.Name}
	problem := func(what string, err error) {
		st.Problems = append(st.Problems, fmt.Sprintf("%s: %v", what, err))
	}
	var err error
	if st.Container, err = p.Tau.Container.State(); err != nil {
		problem("container", err)
	}
	if cfg, err := config.Load(p.Dir); err != nil {
		problem("config", err)
	} else {
		st.Drift = cfg.Diff()
		st.Image, err = p.Tau.imageStatus()
		if err != nil {
			problem("image", err)
		}
	}
	if st.Container.Running {
		if st.SkillsPending, err = p.Skills.Drift(); err != nil {
			problem("skills", err)
		}
	}
	return st
}

func (t *Tau) imageStatus() (build.ImageStatus, error) {
	cfgs, err := t.Configs()
	if err != nil {
		return build.ImageUnknown, err
	}
	plan, err := t.Images.Plan(cfgs)
	if err != nil {
		return build.ImageUnknown, err
	}
	return t.Images.Status(plan.Hash)
}

// Sessions lists the sessions of every profile.
func (t *Tau) Sessions() ([]session.Info, error) {
	all, err := t.All()
	if err != nil {
		return nil, err
	}
	var out []session.Info
	for _, p := range all {
		infos, err := p.Sessions.Sessions()
		if err != nil {
			return nil, err
		}
		out = append(out, infos...)
	}
	return out, nil
}

// SessionKey identifies a session across profiles.
func SessionKey(i session.Info) string { return i.Profile + "/" + i.Name }

// Snapshot lists every profile's sessions with the last n lines of each
// screen, keyed by SessionKey: one docker call per profile. The container
// must be running.
func (t *Tau) Snapshot(n int) ([]session.Info, map[string][]string, error) {
	all, err := t.All()
	if err != nil {
		return nil, nil, err
	}
	var infos []session.Info
	screens := map[string][]string{}
	for _, p := range all {
		in, sc, err := p.Sessions.Snapshot(n)
		if err != nil {
			return nil, nil, err
		}
		for _, i := range in {
			screens[SessionKey(i)] = sc[i.Name]
		}
		infos = append(infos, in...)
	}
	return infos, screens, nil
}

// RepoDir is the tau checkout: dir when set, else the directory holding this
// binary after following symlinks, so /usr/local/bin/tau works.
func RepoDir(dir string) string {
	if dir != "" {
		return dir
	}
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Dir(exe)
}
