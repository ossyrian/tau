package container

import (
	"fmt"
	"io"
	"os/exec"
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
	if err := Prepare(spec, l.Repo, gitTracked); err != nil {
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
