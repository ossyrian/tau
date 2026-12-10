// Package name holds the patterns for the names tau puts into shells, paths
// and container user names, so every package checks a name the same way.
package name

import (
	"hash/fnv"
	"regexp"
)

var (
	// Var is a shell variable name.
	Var = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// File is one path component that cannot climb out, hide or hold a separator.
	File = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	// User is the part of a container user name that tau chooses, as in
	// "p-<name>" or "tx-<name>". Debian allows 32 characters and no dots.
	User = regexp.MustCompile(`^[a-z][a-z0-9-]{0,23}$`)
	// Package is a package name, which becomes a marker file name.
	Package = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	// Effort is an effort's name, which ends its log's file name after the
	// date: lowercase words joined by hyphens.
	Effort = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

// UID maps n to a stable uid in [base, base+span), so the same name owns the
// same files on every host and after every rebuild.
func UID(n string, base, span int) int {
	h := fnv.New32a()
	h.Write([]byte(n))
	return base + int(h.Sum32()%uint32(span))
}
