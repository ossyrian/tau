package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ossyrian/tau/internal/config"
	"github.com/ossyrian/tau/internal/profile"
	"github.com/ossyrian/tau/internal/proxy"
)

const awsDefs = `proxies:
  packages:
    aws-cli: {script: install-aws}
  defs:
    aws:
      package: aws-cli
      binary: bin/aws
      agent_command: aws
      description: AWS CLI
    gh:
      system_binary: /usr/bin/gh
      agent_command: gh
      runs_in: agent_directory
  active: [aws]
`

// proxyHarness has awsDefs in the default profile and a running container,
// so a change reaches the proxy servers.
func proxyHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, awsDefs, "")
	h.docker.Start()
	return h
}

// reloads counts the reloads the servers got: each reinstalls the shims.
func (h *harness) reloads() int {
	n := 0
	for i, c := range h.docker.Calls {
		if c[0] == "exec" && strings.Contains(h.docker.Stdin[i], "mkdir -p "+proxy.ShimDir) {
			n++
		}
	}
	return n
}

// served lists the proxies whose servers were started with fresh credentials.
func (h *harness) served() []string {
	var out []string
	for _, c := range h.docker.Calls {
		if i := slices.Index(c, `tau-proxy serve "$1" < "$2"`); i >= 0 {
			out = append(out, c[i+2])
		}
	}
	return out
}

func secretsOf(h *harness) *proxy.Secrets {
	return &proxy.Secrets{Dir: filepath.Join(h.home, "secrets")}
}

func TestProxyListShowsEachDefinitionAndWhetherTheProfileUsesIt(t *testing.T) {
	h := proxyHarness(t)
	if code := h.app.Run([]string{"proxies", "list"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	assertHasWords(t, rowOf(t, h.out.String(), "aws"), "yes")
	assertHasWords(t, rowOf(t, h.out.String(), "gh"), "no")
}

func TestProgramPathIsAbsoluteForSystemAndPackagedBinaries(t *testing.T) {
	if got := proxy.ProgramPath(config.Proxy{SystemBinary: "/usr/bin/git"}); got != "/usr/bin/git" {
		t.Errorf("system: %q", got)
	}
	got := proxy.ProgramPath(config.Proxy{Package: "aws-cli", Binary: "bin/aws"})
	if want := proxy.PackagePrefix("aws-cli") + "/bin/aws"; got != want {
		t.Errorf("packaged: %q want %q", got, want)
	}
}

func TestProxyUseAndUnuseChangeTheProfilesList(t *testing.T) {
	h := proxyHarness(t)
	if code := h.app.Run([]string{"proxies", "activate", "gh"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	data, _ := os.ReadFile(filepath.Join(h.home, "config.yaml"))
	if !strings.Contains(string(data), "gh") || !strings.Contains(string(data), "aws") {
		t.Errorf("config:\n%s", data)
	}
	if h.reloads() != 1 {
		t.Errorf("reloads %d: a change must reach the running servers", h.reloads())
	}
	if code := h.app.Run([]string{"proxies", "deactivate", "aws"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	h.out.Reset()
	h.app.Run([]string{"proxies", "list"})
	assertHasWords(t, rowOf(t, h.out.String(), "aws"), "no")
	assertHasWords(t, rowOf(t, h.out.String(), "gh"), "yes")
}

func TestProxyUseRefusesAnUndefinedProxyAndRepeats(t *testing.T) {
	h := proxyHarness(t)
	if code := h.app.Run([]string{"proxies", "activate", "ghost"}); code != 1 || !strings.Contains(h.err.String(), "ghost") {
		t.Errorf("exit %d err %q", code, h.err)
	}
	if code := h.app.Run([]string{"proxies", "activate", "aws"}); code != 1 || !strings.Contains(h.err.String(), "already") {
		t.Errorf("repeat: exit %d err %q", code, h.err)
	}
	if code := h.app.Run([]string{"proxies", "deactivate", "gh"}); code != 1 || !strings.Contains(h.err.String(), "not active") {
		t.Errorf("unuse: exit %d err %q", code, h.err)
	}
}

func TestProxyEnvSetStoresASecretAndNeverPrintsIt(t *testing.T) {
	h := proxyHarness(t)
	if code := h.app.Run([]string{"proxies", "env", "set", "aws", "AWS_SECRET_ACCESS_KEY", "super-secret-value"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	if strings.Contains(h.out.String()+h.err.String(), "super-secret-value") {
		t.Errorf("the secret was echoed: %q %q", h.out, h.err)
	}
	st, err := os.Stat(filepath.Join(h.home, "secrets", "aws.env"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("secret file: %v %v", st, err)
	}
	if h.reloads() != 1 {
		t.Errorf("reloads %d", h.reloads())
	}
}

func TestProxyEnvSetAcceptsKeyEqualsValueAndRefusesAnUndefinedProxy(t *testing.T) {
	h := proxyHarness(t)
	if code := h.app.Run([]string{"proxies", "env", "set", "aws", "A=b=c"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	vars, _ := secretsOf(h).Vars("aws")
	if len(vars) != 1 || vars[0].Key != "A" || vars[0].Value != "b=c" {
		t.Errorf("got %v", vars)
	}
	if code := h.app.Run([]string{"proxies", "env", "set", "ghost", "A", "b"}); code != 1 {
		t.Error("a secret was stored for an undefined proxy")
	}
	if _, err := os.Stat(filepath.Join(h.home, "secrets", "ghost.env")); err == nil {
		t.Error("a file was made for an undefined proxy")
	}
}

func TestProxyEnvLsMasksValuesUnlessAsked(t *testing.T) {
	h := proxyHarness(t)
	secretsOf(h).Set("aws", "AWS_SECRET_ACCESS_KEY", "wJalrXUtnFEMI-K7MDENG")
	h.app.Run([]string{"proxies", "env", "list", "aws"})
	if strings.Contains(h.out.String(), "wJalrXUtnFEMI") || !strings.Contains(h.out.String(), "AWS_SECRET_ACCESS_KEY") {
		t.Errorf("masked listing: %q", h.out)
	}
	h.out.Reset()
	h.app.Run([]string{"proxies", "env", "list", "aws", "--show"})
	if !strings.Contains(h.out.String(), "wJalrXUtnFEMI-K7MDENG") {
		t.Errorf("--show: %q", h.out)
	}
}

func TestProxyEnvUnsetRemovesAKeyAndReloads(t *testing.T) {
	h := proxyHarness(t)
	secretsOf(h).Set("aws", "A", "1")
	if code := h.app.Run([]string{"proxies", "env", "unset", "aws", "A"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	if v, _ := secretsOf(h).Vars("aws"); len(v) != 0 || h.reloads() != 1 {
		t.Errorf("vars %v reloads %d", v, h.reloads())
	}
	if code := h.app.Run([]string{"proxies", "env", "unset", "aws", "A"}); code != 1 {
		t.Error("a missing key was reported as removed")
	}
}

func TestProxyReloadAsksTheServersToReload(t *testing.T) {
	h := proxyHarness(t)
	if code := h.app.Run([]string{"proxies", "reload"}); code != 0 || h.reloads() != 1 {
		t.Errorf("exit %d reloads %d err %q", code, h.reloads(), h.err)
	}
}

func TestAReloadFailureAfterAChangeIsReportedButTheChangeStays(t *testing.T) {
	h := proxyHarness(t)
	h.docker.State.Running = false
	code := h.app.Run([]string{"proxies", "env", "set", "aws", "A", "1"})
	if code != 1 || !strings.Contains(h.err.String(), "saved") {
		t.Errorf("exit %d err %q", code, h.err)
	}
	if v, _ := secretsOf(h).Vars("aws"); len(v) != 1 {
		t.Error("the change was lost")
	}
}

func TestEachProfileChoosesItsOwnProxiesButSharesTheDefinitions(t *testing.T) {
	h := proxyHarness(t)
	p, _ := profile.Set{Root: h.home}.Create("work")
	write(t, p.ConfigFile(), "proxies:\n  active: [gh]\n")
	h.app.Run([]string{"proxies", "list", "-p", "work"})
	assertHasWords(t, rowOf(t, h.out.String(), "aws"), "no")
	assertHasWords(t, rowOf(t, h.out.String(), "gh"), "yes")
	h.out.Reset()
	h.app.Run([]string{"proxies", "list"})
	assertHasWords(t, rowOf(t, h.out.String(), "aws"), "yes")
	assertHasWords(t, rowOf(t, h.out.String(), "gh"), "no")
}

func TestAProfileCannotDefineItsOwnProxies(t *testing.T) {
	h := proxyHarness(t)
	p, _ := profile.Set{Root: h.home}.Create("work")
	write(t, p.ConfigFile(), awsDefs)
	if code := h.app.Run([]string{"proxies", "list", "-p", "work"}); code != 1 || !strings.Contains(h.err.String(), "default profile") {
		t.Errorf("exit %d err %q", code, h.err)
	}
}

func TestProxyRefreshNamesGoToTheServers(t *testing.T) {
	h := proxyHarness(t)
	if code := h.app.Run([]string{"proxies", "refresh", "aws"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	if !slices.Equal(h.served(), []string{"aws"}) || h.reloads() != 0 {
		t.Errorf("served %v reloads %d", h.served(), h.reloads())
	}
	if !strings.Contains(h.out.String(), "aws") {
		t.Errorf("out %q", h.out)
	}
}

func TestProxyRefreshWithNoNamesRefreshesEveryUsedProxy(t *testing.T) {
	h := proxyHarness(t)
	write(t, filepath.Join(h.home, "config.yaml"), strings.Replace(awsDefs, "active: [aws]", "active: [aws, gh]", 1))
	if code := h.app.Run([]string{"proxies", "refresh"}); code != 0 || !slices.Equal(h.served(), []string{"aws", "gh"}) {
		t.Errorf("exit %d served %v err %q", code, h.served(), h.err)
	}
}

func TestProxyRefreshOfAnUnusedOrUnknownProxyFailsWithItsName(t *testing.T) {
	for _, n := range []string{"ghost", "gh"} {
		h := proxyHarness(t)
		if code := h.app.Run([]string{"proxies", "refresh", n}); code != 1 || !strings.Contains(h.err.String(), n) || len(h.served()) != 0 {
			t.Errorf("%s: exit %d err %q served %v", n, code, h.err, h.served())
		}
	}
}

func TestProxyRefreshFailureIsReported(t *testing.T) {
	h := proxyHarness(t)
	h.docker.State.Running = false
	if code := h.app.Run([]string{"proxies", "refresh", "aws"}); code != 1 {
		t.Errorf("exit %d", code)
	}
}

func TestProxyListShowsTheProgramAndWhetherItSeesTheAgentsFiles(t *testing.T) {
	h := proxyHarness(t)
	h.app.Run([]string{"proxies", "list"})
	aws, gh := rowOf(t, h.out.String(), "aws"), rowOf(t, h.out.String(), "gh")
	assertHasWords(t, aws, proxy.ProgramPath(config.Proxy{Package: "aws-cli", Binary: "bin/aws"}), "no")
	assertHasWords(t, gh, "/usr/bin/gh")
	if slices.Index(gh, "yes") < 0 {
		t.Errorf("gh runs in the agent's directory, so it sees the agent's files: %q", gh)
	}
}
