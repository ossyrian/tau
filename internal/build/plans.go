package build

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"strings"

	"github.com/ossyrian/tau/internal/config"
	"github.com/ossyrian/tau/internal/profile"
)

// ProfilePlan is one profile with the packages it installs.
type ProfilePlan struct {
	Profile profile.Profile
	Entries []config.Entry
	// Workspace is where the profile's agent works. The profile's user joins
	// its group. The Dockerfile makes the shared one and puts the default
	// profile in its group.
	Workspace profile.Workspace
}

// SharedGroup owns the directory that holds the shared workspace.
const SharedGroup = profile.SharedGroup

// RenderPlans returns the Dockerfile section for every profile, the default
// profile first. All profiles share one image: a named profile gets its own
// user, and its "as: user" packages run as that user. "as: root" packages
// install system-wide, so every profile sees them.
//
// With only the default profile the result is exactly Render's.
func RenderPlans(plans []ProfilePlan) (string, error) {
	var b strings.Builder
	for _, p := range plans {
		if p.Profile.Name != profile.Default {
			b.WriteString(userSection(p))
		}
	}
	for _, p := range plans {
		user, markers := p.Profile.User, MarkerDir
		if p.Profile.Name != profile.Default {
			markers = path.Join(MarkerDir, user)
		}
		if err := renderFor(&b, user, markers, p.Entries); err != nil {
			if p.Profile.Name == profile.Default {
				return "", err
			}
			return "", fmt.Errorf("profile %q: %w", p.Profile.Name, err)
		}
	}
	b.WriteString("USER pi\n")
	return b.String(), nil
}

// userSection creates a profile's user. The home is mode 700, so no other
// profile's user, and not the agent of another profile, can read into it. A
// workspace of the profile's own gets a group and a parent directory only that
// group may enter, as the Dockerfile does for the shared one, so a proxy that
// runs in it can be let in without being let into the home.
func userSection(p ProfilePlan) string {
	h, u := p.Profile.Home(), p.Profile.User
	ws := fmt.Sprintf(" && usermod -aG %s %s", p.Workspace.Group, u)
	if p.Workspace.Group != SharedGroup {
		ws = fmt.Sprintf(" && groupadd -r %[1]s && usermod -aG %[1]s %[2]s && \\\n    install -d -m 2770 -o root -g %[1]s %[3]s",
			p.Workspace.Group, u, path.Dir(p.Workspace.Dir))
	}
	return fmt.Sprintf(`USER root
RUN useradd -m -u %[1]d -d %[2]s -s /bin/zsh -G tau-clients %[3]s && chmod 700 %[2]s%[4]s && \
    mkdir -p %[2]s/.treehouse %[2]s/share %[2]s/.config/tau && \
    ln -s %[2]s/.pi/agent/treehouse %[2]s/.config/treehouse && \
    chown -R %[3]s:%[3]s %[2]s
COPY --chown=%[1]d:%[1]d zshrc.base %[2]s/.zshrc
`, p.Profile.UID, h, u, ws)
}

// PlansHash identifies the whole build: every profile and every package in it.
// With only the default profile it equals ConfigHash of its entries, so an
// image built before profiles existed still counts as current.
func PlansHash(plans []ProfilePlan) string {
	if len(plans) == 1 && plans[0].Profile.Name == profile.Default {
		return ConfigHash(plans[0].Entries)
	}
	h := sha256.New()
	fmt.Fprintf(h, "profiles=%d;", len(plans))
	for _, p := range plans {
		fmt.Fprintf(h, "%d:%s/%d/%s=%s;", len(p.Profile.Name), p.Profile.Name, p.Profile.UID, p.Workspace.Dir, ConfigHash(p.Entries))
	}
	return hex.EncodeToString(h.Sum(nil))
}
