package container

import (
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
)

// Docker runs the docker CLI and returns its stdout.
type Docker interface {
	Output(args ...string) (string, error)
}

// Outcome is what a lifecycle command did. The caller words it for its reader.
type Outcome string

const (
	Started        Outcome = "started"
	AlreadyRunning Outcome = "already-running"
	Stopped        Outcome = "stopped"
	NotRunning     Outcome = "not-running"
	Restarted      Outcome = "restarted"
)

// Text is the outcome as a person reads it, and a hint to go with it.
func (o Outcome) Text() (text, hint string) {
	switch o {
	case AlreadyRunning:
		return "already running", ""
	case NotRunning:
		return "not running", ""
	case Stopped:
		return "stopped", "sessions lost"
	case Restarted:
		return "restarted", "previous sessions lost"
	}
	return string(o), ""
}

// Lifecycle creates, removes and inspects the tau container.
type Lifecycle struct {
	D    Docker
	Spec Spec
	// Repo is the tau checkout, the source of pi-config.
	Repo   string
	Stderr io.Writer
}

func (l *Lifecycle) exists() bool {
	_, err := l.D.Output("container", "inspect", l.Spec.Name)
	return err == nil
}

// Running reports whether the container exists and is running.
func (l *Lifecycle) Running() bool {
	out, err := l.D.Output("container", "inspect", "-f", "{{.State.Running}}", l.Spec.Name)
	return err == nil && strings.TrimSpace(out) == "true"
}

// Create makes a fresh container for the given profiles and rules
// directory, removing any old one first. A fresh container picks up every
// change to mounts and ports, which `docker start` would not.
func (l *Lifecycle) Create(profiles []Member, rules string) error {
	spec := l.Spec
	spec.Profiles, spec.Rules = profiles, rules
	if l.exists() {
		if _, err := l.D.Output("rm", "-f", spec.Name); err != nil {
			return err
		}
	}
	if err := Prepare(spec, l.Repo, gitShipped); err != nil {
		return err
	}
	if _, err := l.D.Output(RunArgs(spec, l.Stderr)...); err != nil {
		return fmt.Errorf("docker run: %w", err)
	}
	return nil
}

// Stop removes the container. Its sessions are lost.
func (l *Lifecycle) Stop() (Outcome, error) {
	if !l.exists() {
		return NotRunning, nil
	}
	if _, err := l.D.Output("rm", "-f", l.Spec.Name); err != nil {
		return "", err
	}
	return Stopped, nil
}

// gitShipped is what git says tau ships under dir: the files it tracks, and
// every version of each file it tracked once and tracks no longer.
func gitShipped(dir string) (Shipped, error) {
	files, err := gitTracked(dir)
	if err != nil {
		return Shipped{}, err
	}
	head := exec.Command("git", "rev-parse", "--verify", "--quiet", "HEAD")
	head.Dir = dir
	if head.Run() != nil {
		return Shipped{Files: files}, nil // no commit yet, so nothing was ever retired
	}
	// --raw lists each change to a file with the blob it had before and after.
	log := exec.Command("git", "log", "--no-renames", "--format=", "--raw", "--no-abbrev", "--relative", "--", ".")
	log.Dir = dir
	out, err := log.Output()
	if err != nil {
		return Shipped{}, fmt.Errorf("git log in %s: %w", dir, err)
	}
	blobs := map[string][]string{}
	for line := range strings.Lines(string(out)) {
		meta, path, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		f := strings.Fields(meta)
		if !ok || len(f) < 4 || slices.Contains(files, path) {
			continue
		}
		for _, blob := range f[2:4] {
			if strings.Trim(blob, "0") != "" && !slices.Contains(blobs[path], blob) {
				blobs[path] = append(blobs[path], blob)
			}
		}
	}
	retired := make(map[string][]Digest, len(blobs))
	for path, ids := range blobs {
		for _, id := range ids {
			show := exec.Command("git", "cat-file", "blob", id)
			show.Dir = dir
			data, err := show.Output()
			if err != nil {
				return Shipped{}, fmt.Errorf("git cat-file %s in %s: %w", id, dir, err)
			}
			retired[path] = append(retired[path], DigestOf(data))
		}
	}
	return Shipped{Files: files, Retired: retired}, nil
}

// gitTracked lists the files git tracks under dir, relative to dir.
func gitTracked(dir string) ([]string, error) {
	cmd := exec.Command("git", "ls-files", "-z")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files in %s: %w", dir, err)
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), nil
}
