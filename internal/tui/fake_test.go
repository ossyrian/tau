package tui

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ossyrian/tau/internal/build"
	"github.com/ossyrian/tau/internal/config"
	"github.com/ossyrian/tau/internal/dockertest"
	"github.com/ossyrian/tau/internal/envfile"
	"github.com/ossyrian/tau/internal/tau"
)

// fixture is a tau home in a temporary directory with a fake docker and a
// running container. The interface acts on its default profile.
type fixture struct {
	t        *testing.T
	userHome string
	home     string // the default profile's directory, which holds config.yaml
	docker   *dockertest.Docker
	tau      *tau.Tau
	prof     *tau.Profile
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	userHome, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	f := &fixture{t: t, userHome: userHome, home: filepath.Join(userHome, ".tau"), docker: &dockertest.Docker{}}
	writeFile(t, filepath.Join(repo, "Dockerfile"), "FROM scratch\n"+build.Marker+"\n")
	writeFile(t, filepath.Join(f.home, "config.yaml"), "packages:\n  a: {script: sa}\n")
	f.tau = tau.Open(tau.Options{
		Home: userHome, TauHome: f.home, Repo: repo,
		ContainerName: "tau", ImageTag: "tau:latest", Ports: "8400", PiCmd: "pi",
		Docker: f.docker, Stderr: io.Discard,
	})
	f.docker.Start()
	f.prof = f.profile("")
	return f
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// profile opens the named profile, creating it when it does not exist.
func (f *fixture) profile(name string) *tau.Profile {
	f.t.Helper()
	if name != "" && name != "default" {
		if _, err := f.tau.Profiles.Select(name); err != nil {
			if _, err := f.tau.Profiles.Create(name); err != nil {
				f.t.Fatal(err)
			}
		}
	}
	p, err := f.tau.Profile(name)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func writeConfig(t *testing.T, f *fixture, base, runtime string) {
	t.Helper()
	writeFile(t, filepath.Join(f.home, "config.yaml"), base)
	if runtime != "" {
		writeFile(t, filepath.Join(f.home, "config.runtime.yaml"), runtime)
	}
}

// addSkill makes a skill in the default search path and returns its directory.
func (f *fixture) addSkill(name, body string) string {
	f.t.Helper()
	dir := filepath.Join(f.userHome, ".agents", "skills", name)
	writeFile(f.t, filepath.Join(dir, "SKILL.md"), body)
	return dir
}

// activeSkills is skills.active in config.yaml.
func (f *fixture) activeSkills() []string {
	s, err := config.LoadSkills(f.home)
	if err != nil {
		f.t.Fatal(err)
	}
	return s.Active
}

// setVars writes the default profile's .env.
func (f *fixture) setVars(lines ...string) {
	writeFile(f.t, f.prof.EnvFile(), strings.Join(lines, "\n")+"\n")
}

func (f *fixture) vars() []envfile.Var {
	v, err := envfile.List(f.prof.EnvFile())
	if err != nil {
		f.t.Fatal(err)
	}
	return v
}

// activeProxies is proxies.active in config.yaml.
func (f *fixture) activeProxies() []string {
	p, err := config.LoadProxies(f.home)
	if err != nil {
		f.t.Fatal(err)
	}
	return p.Active
}

// addSession starts a session of the named profile in the container.
func (f *fixture) addSession(profile, name string) {
	f.docker.AddSession(f.profile(profile).User, name)
}

// state is everything an action can change: the config, the .env and the
// docker calls so far.
func (f *fixture) state() string {
	cfg, _ := os.ReadFile(filepath.Join(f.home, "config.yaml"))
	env, _ := os.ReadFile(f.prof.EnvFile())
	return string(cfg) + "\x00" + string(env) + "\x00" + strings.Join(f.docker.Did(), "\n")
}

// ran reports whether a docker call starts with first.
func (f *fixture) ran(first string) bool {
	return slices.ContainsFunc(f.docker.Calls, func(c []string) bool { return c[0] == first })
}

// sent lists what was typed into sessions, one entry per input, as
// "send:<profile>/<session>:<text>/<key>".
func (f *fixture) sent() []string {
	var out []string
	for _, c := range f.docker.Calls {
		i := slices.Index(c, "tmux")
		if c[0] != "exec" || i < 0 || !slices.Contains(c, "send-keys") {
			continue
		}
		profile := strings.TrimPrefix(c[slices.Index(c, "-u")+1], "p-")
		if profile == "pi" {
			profile = "default"
		}
		for cmd := range strings.SplitSeq(strings.Join(c[i+5:], "\x00"), "\x00;\x00") {
			a := strings.Split(cmd, "\x00")
			session := strings.Trim(a[2], "=:")
			text, key := "", a[3]
			if a[3] == "-l" {
				text, key = a[5], ""
			}
			out = append(out, "send:"+profile+"/"+session+":"+strconv.Quote(text)+"/"+strconv.Quote(key))
		}
	}
	return out
}
