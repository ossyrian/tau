// Package build turns the resolved packages of every profile into the
// Dockerfile section that installs them, and builds the image.
package build

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/ossyrian/tau/internal/config"
	"github.com/ossyrian/tau/internal/shell"
)

// MarkerDir holds one file per installed package inside the image. Each file
// contains the package's Hash, so a later check can tell whether the image
// matches the current config.
const MarkerDir = "/etc/tau/installed"

// renderFor writes the packages of one user. Their markers go in markerDir,
// owned by user; an "as: user" package runs as user.
func renderFor(b *strings.Builder, user, markerDir string, entries []config.Entry) error {
	fmt.Fprintf(b, "USER root\nRUN install -d -o %s -g %s %s\n", user, user, markerDir)
	for _, e := range entries {
		block, err := renderEntry(e, user, markerDir)
		if err != nil {
			return fmt.Errorf("package %q: %w", e.Name, err)
		}
		b.WriteString(block)
	}
	return nil
}

func renderEntry(e config.Entry, userName, markerDir string) (string, error) {
	if err := e.Validate(); err != nil {
		return "", err
	}
	if err := checkText(e.Script, e.Check, e.Vars); err != nil {
		return "", err
	}
	for k, v := range e.Env {
		if strings.ContainsAny(v, "\x00\n\r") {
			return "", fmt.Errorf("env.%s must be a single line without NUL bytes", k)
		}
	}
	user := "root"
	if e.As == config.AsUser {
		user = userName
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# package: %s\nUSER %s\n", e.Name, user)
	for _, k := range slices.Sorted(maps.Keys(e.Env)) {
		fmt.Fprintf(&b, "ENV %s=%s\n", k, dockerQuote(e.Env[k]))
	}
	scripts := e.Script
	if len(e.Apt) > 0 {
		scripts = []string{aptScript(e.Apt)}
	}
	body := exports(e.Vars) + install(e.Check, "tau: "+e.Name, scripts) +
		fmt.Sprintf("printf '%%s\\n' '%s' > %s/%s\n", Hash(e), markerDir, e.Name)
	b.WriteString(runBlock(body))
	return b.String(), nil
}

// exports sets each variable for the script that follows.
func exports(vars map[string]string) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		fmt.Fprintf(&b, "export %s=%s\n", k, shell.Quote(vars[k]))
	}
	return b.String()
}

// install runs each script in its own subshell, so one script's directory
// changes and variables do not leak into the next, while set -e still
// applies. With a check, the scripts run only when the check fails. The
// check's closing paren is on its own line, so a check that ends in a comment
// cannot swallow it.
func install(check, label string, scripts []string) string {
	var b strings.Builder
	for _, s := range scripts {
		b.WriteString("(\n" + strings.TrimRight(s, "\n") + "\n)\n")
	}
	if check == "" {
		return b.String()
	}
	return fmt.Sprintf("if (\n%s\n) >/dev/null 2>&1; then\necho \"%s: already installed, skipping\"\nelse\n%sfi\n", check, label, b.String())
}

// runBlock runs body with bash in one RUN, as a heredoc whose delimiter
// appears nowhere in body.
func runBlock(body string) string {
	delim := "TAU_EOS"
	for i := 1; strings.Contains(body, delim); i++ {
		delim = "TAU_EOS_" + strconv.Itoa(i)
	}
	return fmt.Sprintf("RUN bash -eo pipefail <<'%s'\n%s%s\n", delim, body, delim)
}

func aptScript(pkgs []string) string {
	return "export DEBIAN_FRONTEND=noninteractive\n" +
		"apt-get update\n" +
		"apt-get install -y --no-install-recommends " + strings.Join(pkgs, " ") + "\n" +
		"rm -rf /var/lib/apt/lists/*"
}

// checkText rejects text that a heredoc cannot carry to the shell.
func checkText(scripts []string, check string, vars map[string]string) error {
	if slices.ContainsFunc(scripts, func(s string) bool { return strings.ContainsRune(s, 0) }) {
		return errors.New("script contains a NUL byte")
	}
	if strings.ContainsRune(check, 0) {
		return errors.New("check contains a NUL byte")
	}
	for k, v := range vars {
		if strings.ContainsRune(v, 0) {
			return fmt.Errorf("vars.%s contains a NUL byte", k)
		}
	}
	return nil
}

// dockerQuote double-quotes s for a Dockerfile ENV value, so $ stays literal.
func dockerQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`).Replace(s) + `"`
}

// fields writes tagged, length-prefixed values into a hash, so values cannot
// run together and match a different input.
type fields struct{ hash.Hash }

func newFields() fields { return fields{sha256.New()} }

func (f fields) str(tag, s string) { fmt.Fprintf(f, "%s%d:%s;", tag, len(s), s) }

func (f fields) list(tag, item string, l []string) {
	fmt.Fprintf(f, "%s[%d]", tag, len(l))
	for _, s := range l {
		f.str(item, s)
	}
}

func (f fields) dict(tag string, m map[string]string) {
	fmt.Fprintf(f, "%s{%d}", tag, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		f.str("k", k)
		f.str("v", m[k])
	}
}

func (f fields) sum() string { return hex.EncodeToString(f.Sum(nil)) }

// Hash identifies what an entry installs: its scripts or apt list, check, user,
// env and vars. The name and needs are left out, because changing them does not
// change what is installed.
func Hash(e config.Entry) string {
	f := newFields()
	f.str("as", cmp.Or(e.As, config.AsRoot))
	f.str("check", e.Check)
	f.list("script", "i", e.Script)
	f.list("apt", "i", e.Apt)
	f.dict("env", e.Env)
	f.dict("vars", e.Vars)
	return f.sum()
}

// ConfigHash identifies a whole install plan: every entry's name and Hash, in order.
func ConfigHash(entries []config.Entry) string {
	f := newFields()
	fmt.Fprintf(f, "n=%d;", len(entries))
	for _, e := range entries {
		fmt.Fprintf(f, "%d:%s=%s;", len(e.Name), e.Name, Hash(e))
	}
	return f.sum()
}
