package container

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/ossyrian/tau/internal/profile"
	"github.com/ossyrian/tau/internal/skills"
)

// SharedWorkspace is where the shared workspace is mounted. Its parent is
// readable only by the group tau-shared, so a profile with an isolated
// workspace cannot see it. /workspace links here.
const SharedWorkspace = profile.SharedWorkspaceDir

// Member is one profile in the container.
type Member struct {
	Profile profile.Profile
	// Workspace is the host directory this profile mounts at WorkspaceDest.
	// It is empty when the profile uses the shared workspace, which the
	// default profile mounts.
	Workspace     string
	WorkspaceDest string
	// Live maps a name to a host directory, mounted at WorkspaceDest/<name>.
	Live map[string]string
	// Skills are the active skills to mount; the caller resolves them.
	Skills []skills.Mount
}

// Shared reports whether the member sees the shared workspace.
func (m Member) Shared() bool { return m.WorkspaceDest == SharedWorkspace }

// Spec holds the host paths and settings that go into `docker run`.
type Spec struct {
	Name, Image, Ports string
	Home               string // host home directory
	// Profiles lists every profile, the default first.
	Profiles []Member
	// Rules is the host directory of rules that apply in every repo. Empty
	// means none.
	Rules string
}

// RunArgs returns the arguments for `docker run`. Warnings about skipped
// mounts go to warn. The container gets no environment from the host and no
// credentials: those live in proxies, outside the agent's reach. Mount order
// matters: live workspaces come after the workspace mount so they sit on top
// of it.
func RunArgs(s Spec, warn io.Writer) []string {
	// no-new-privileges: a setuid binary cannot raise a process above its user,
	// so one profile's user cannot become another's.
	a := []string{"run", "-d", "--name", s.Name, "--security-opt", "no-new-privileges",
		"-e", "TAU_PORTS=" + s.Ports, "-e", "TREEHOUSE_ROOT=."}
	a = append(a, PortArgs(s.Ports)...)
	for _, m := range s.Profiles {
		a = append(a, memberArgs(m, s.Home, warn)...)
	}
	a = append(a, RulesArgs(s.Rules, warn)...)
	return append(a, s.Image)
}

func memberArgs(m Member, homeOf string, warn io.Writer) []string {
	p, home := m.Profile, m.Profile.Home()
	a := []string{
		"-v", p.Treehouse() + ":" + home + "/.treehouse",
		"-v", p.Scripts() + ":" + home + "/scripts",
		"-v", p.Share() + ":" + home + "/share",
		"-v", p.PiDir() + ":" + home + "/.pi",
		"-v", p.Efforts() + ":" + home + "/efforts",
		"-v", p.EffortState() + ":" + home + "/.effort",
	}
	if m.Workspace != "" {
		a = append(a, "-v", m.Workspace+":"+m.WorkspaceDest)
	}
	if exists(p.GitConfig()) {
		a = append(a, "-v", p.GitConfig()+":"+home+"/.gitconfig:ro")
	}
	if exists(p.Zshrc()) {
		a = append(a, "-v", p.Zshrc()+":"+home+"/.config/tau/zshrc")
	}
	if exists(p.Vimrc()) {
		a = append(a, "-v", p.Vimrc()+":"+home+"/.vimrc")
	}
	a = append(a, SkillArgs(home, m.Skills)...)
	return append(a, LiveWorkspaceMounts(m.Live, homeOf, m.WorkspaceDest, warn)...)
}

func exists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// retiredState holds the runtime state of extensions tau no longer ships,
// by paths under a profile's Pi directory. agent/subagent-state held the
// beacons and registry of subagent-sessions, which the bus replaced.
var retiredState = []string{"agent/subagent-state"}

// Shipped is what tau ships in a pi-config directory, by paths relative to it.
type Shipped struct {
	// Files are the files tau ships now.
	Files []string
	// Retired holds each file tau shipped once and ships no longer, with the
	// digest of each version it shipped.
	Retired map[string][]Digest
}

// Digest is the SHA-256 of a file's content.
type Digest [sha256.Size]byte

// DigestOf is the digest of data.
func DigestOf(data []byte) Digest { return sha256.Sum256(data) }

// Prepare creates the host directories every profile mounts and refreshes the tau-standard Pi
// config of each profile. ship says which files under a directory belong to
// tau: those are copied over the runtime copies. A file tau no longer ships
// is removed while it holds a version tau shipped. Files the user owns or
// changed are never touched.
func Prepare(s Spec, repo string, ship func(dir string) (Shipped, error)) error {
	for _, m := range s.Profiles {
		p := m.Profile
		dirs := []string{
			p.Scripts(), p.Share(), p.Treehouse(), p.Efforts(), p.EffortState(),
			filepath.Join(p.PiDir(), "agent", "skills"),
			filepath.Join(p.PiDir(), "agent", "treehouse"),
		}
		if m.Workspace != "" {
			dirs = append(dirs, m.Workspace)
		}
		for _, d := range dirs {
			if err := os.MkdirAll(d, 0o755); err != nil {
				return err
			}
		}
		if err := seedPiConfig(p.PiDir(), filepath.Join(repo, "pi-config"), ship); err != nil {
			return err
		}
		for _, rel := range retiredState {
			if err := os.RemoveAll(filepath.Join(p.PiDir(), rel)); err != nil {
				return err
			}
		}
	}
	return nil
}

func seedPiConfig(dst, src string, ship func(string) (Shipped, error)) error {
	if st, err := os.Stat(src); err != nil || !st.IsDir() {
		return nil
	}
	if mustAbs(src) == mustAbs(dst) {
		return nil
	}
	shipped, err := ship(src)
	if err != nil {
		return err
	}
	for rel, versions := range shipped.Retired {
		if err := removeRetired(dst, rel, versions); err != nil {
			return err
		}
	}
	for _, rel := range shipped.Files {
		if !filepath.IsLocal(rel) {
			return fmt.Errorf("refusing tracked path outside pi-config: %q", rel)
		}
		clean := filepath.Clean(rel)
		from := filepath.Join(src, clean)
		data, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		st, err := os.Stat(from)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, clean)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(out, data, st.Mode().Perm()); err != nil {
			return err
		}
		if err := os.Chmod(out, st.Mode().Perm()); err != nil { // WriteFile keeps the mode of an existing file
			return err
		}
	}
	return nil
}

// removeRetired removes the file at rel under dst when it holds one of the
// versions tau shipped, and then each directory it leaves empty.
func removeRetired(dst, rel string, versions []Digest) error {
	if !filepath.IsLocal(rel) {
		return fmt.Errorf("refusing retired path outside pi-config: %q", rel)
	}
	path := filepath.Join(dst, filepath.Clean(rel))
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !slices.Contains(versions, DigestOf(data)) {
		return nil
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	for dir := filepath.Dir(path); dir != dst && os.Remove(dir) == nil; dir = filepath.Dir(dir) {
	}
	return nil
}

// mustAbs returns p as an absolute path with symlinks resolved, or p itself
// when that fails.
func mustAbs(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if real, err := filepath.EvalSymlinks(a); err == nil {
		return real
	}
	return a
}
