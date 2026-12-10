package proxy

import (
	"strconv"
	"strings"
	"testing"
)

func TestEachProxyHasItsOwnUserSocketAndDirectory(t *testing.T) {
	if got := UserFor("aws-prod"); got != "tx-aws-prod" {
		t.Errorf("user %q", got)
	}
	if got := SocketFor("aws-prod"); got != "/run/tau-proxy/aws-prod/sock" {
		t.Errorf("socket %q", got)
	}
	if got := DirFor("aws-prod"); got != "/run/tau-proxy/aws-prod" {
		t.Errorf("dir %q", got)
	}
	if UserFor("aws-prod") == UserFor("aws-dev") || SocketFor("a") == SocketFor("b") {
		t.Error("two proxies share an identity")
	}
}

func TestAProxyUIDIsStableAndOutsideTheProfileAndFixedRanges(t *testing.T) {
	if UIDFor("aws") != UIDFor("aws") {
		t.Error("not stable")
	}
	for _, n := range []string{"aws", "git", "gh", "aws-prod", "a", "zzzzzzzzzzzzzzzzzzzzzzzz"} {
		if u := UIDFor(n); u < 30000 || u >= 50000 {
			t.Errorf("%s: uid %d outside 30000-49999", n, u)
		}
	}
}

func TestProxyUIDCollisionsAreReported(t *testing.T) {
	if err := CheckUIDs([]string{"aws", "git"}); err != nil {
		t.Errorf("distinct proxies refused: %v", err)
	}
	a, b := collidingNames()
	err := CheckUIDs([]string{a, b})
	if err == nil || !strings.Contains(err.Error(), a) || !strings.Contains(err.Error(), b) {
		t.Errorf("got %v for %q %q", err, a, b)
	}
}

// collidingNames finds two proxy names that map to one uid.
func collidingNames() (string, string) {
	seen := map[int]string{}
	for i := 0; ; i++ {
		n := "p" + strings.Repeat("x", i%7) + strconv.Itoa(i)
		if prev, ok := seen[UIDFor(n)]; ok {
			return prev, n
		}
		seen[UIDFor(n)] = n
	}
}
