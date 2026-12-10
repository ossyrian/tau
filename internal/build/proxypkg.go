package build

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/ossyrian/tau/internal/config"
	"github.com/ossyrian/tau/internal/proxy"
	"github.com/ossyrian/tau/internal/shell"
)

// proxyMarkerDir holds one file per proxy package, owned by root.
const proxyMarkerDir = "/etc/tau/proxy-installed"

// binariesOf lists, for each package, the files proxies run from it.
func binariesOf(p config.Proxies) map[string][]string {
	out := map[string][]string{}
	for _, d := range p.Defs {
		bin := path.Join(proxy.PackagePrefix(d.Package), d.Binary)
		if d.Package != "" && !slices.Contains(out[d.Package], bin) {
			out[d.Package] = append(out[d.Package], bin)
		}
	}
	for _, bins := range out {
		slices.Sort(bins)
	}
	return out
}

// RenderProxyPackages returns the Dockerfile section that installs the hidden
// packages, or "" when there are none. Each is installed as root into its own
// prefix under proxy.PackageDir, which only the proxy group can enter, so the
// agent cannot run or read the software. The script gets the prefix in $PREFIX.
// The build fails if a proxy's binary is missing once the install is done.
func RenderProxyPackages(p config.Proxies) (string, error) {
	names := p.PackageNames()
	if len(names) == 0 {
		return "", nil
	}
	bins := binariesOf(p)
	var b strings.Builder
	b.WriteString("USER root\n")
	fmt.Fprintf(&b, "RUN install -d -m 750 -o root -g %s %s %s\n", proxy.PackagesGroup, proxy.PackageDir, proxyMarkerDir)
	for _, n := range names {
		pk := p.Packages[n]
		if err := checkText(pk.Script, pk.Check, pk.Vars); err != nil {
			return "", fmt.Errorf("proxy package %q: %w", n, err)
		}
		fmt.Fprintf(&b, "# proxy package: %s\n", n)
		b.WriteString(runBlock(proxyPackageBody(n, pk, bins[n])))
	}
	return b.String(), nil
}

// proxyPackageBody installs with a umask that closes new files to others,
// then closes whatever the installer made to everyone but root and the proxy
// group, and checks that each binary a proxy runs is there.
func proxyPackageBody(n string, pk config.ProxyPackage, bins []string) string {
	prefix := shell.Quote(proxy.PackagePrefix(n))
	var b strings.Builder
	fmt.Fprintf(&b, "umask 027\nexport PREFIX=%s\n%smkdir -p \"$PREFIX\"\n", prefix, exports(pk.Vars))
	b.WriteString(install(pk.Check, "tau: proxy package "+n, pk.Script))
	fmt.Fprintf(&b, "chown -R root:%s \"$PREFIX\"\nchmod -R o-rwx \"$PREFIX\"\nchmod 750 %s\n", proxy.PackagesGroup, prefix)
	for _, bin := range bins {
		fmt.Fprintf(&b, "test -x %s || { echo \"tau: proxy package %s: %s is missing or not executable\" >&2; exit 1; }\n", shell.Quote(bin), n, bin)
	}
	fmt.Fprintf(&b, "printf '%%s\\n' '%s' > %s/%s\n", proxyPackageHash(n, pk, bins), proxyMarkerDir, n)
	return b.String()
}

func proxyPackageHash(n string, pk config.ProxyPackage, bins []string) string {
	f := newFields()
	f.str("name", n)
	f.str("check", pk.Check)
	f.list("script", "i", pk.Script)
	f.dict("vars", pk.Vars)
	f.list("bins", "b", bins)
	return f.sum()
}

// ProxyHash identifies everything the hidden packages install: each package's
// script, check and vars, and the binaries proxies run from it. It is "" when
// there are none, so an image without proxy packages keeps its old hash.
// Descriptions, deny rules, env_from, the active list and system binaries do
// not install anything, so changing them does not make the image stale.
func ProxyHash(p config.Proxies) string {
	names := p.PackageNames()
	if len(names) == 0 {
		return ""
	}
	bins := binariesOf(p)
	f := newFields()
	for _, n := range names {
		fmt.Fprintf(f, "%d:%s=%s;", len(n), n, proxyPackageHash(n, p.Packages[n], bins[n]))
	}
	return f.sum()
}
