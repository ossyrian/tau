package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"
)

// DefaultSkillPath is searched for skills when config.yaml sets no
// skills.paths.
const DefaultSkillPath = "~/.agents/skills"

// Skills is the "skills" section of config.yaml.
//
//	skills:
//	  paths: [~/.agents/skills]   # directories searched for skills
//	  active: [voice, prune]      # skills loaded into the agents
//
// An active entry is a skill name, found in the first path that has it, or a
// path to a skill directory. Discovering a skill never loads it.
type Skills struct {
	Paths  []string
	Active []string
}

// skillsDoc is named because YAML errors print the type.
type skillsDoc struct {
	Skills *struct {
		Paths  *[]string `yaml:"paths"`
		Active []string  `yaml:"active"`
	} `yaml:"skills"`
}

// LoadSkills reads the skills section of config.yaml in dir. A missing file,
// section or "paths" key gives DefaultSkillPath.
func LoadSkills(dir string) (Skills, error) {
	var doc skillsDoc
	path, _, err := readSections(dir, &doc)
	if err != nil {
		return Skills{}, err
	}
	out := Skills{Paths: []string{DefaultSkillPath}}
	if doc.Skills == nil {
		return out, nil
	}
	if doc.Skills.Paths != nil {
		out.Paths = *doc.Skills.Paths
	}
	out.Active = doc.Skills.Active
	if err := out.check(); err != nil {
		return Skills{}, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

func (s Skills) check() error {
	if slices.Contains(s.Paths, "") || slices.Contains(s.Active, "") {
		return errors.New("skills has an empty entry")
	}
	return nil
}

// SaveSkills writes the skills section of config.yaml in dir.
func SaveSkills(dir string, s Skills) error {
	if err := s.check(); err != nil {
		return err
	}
	return editSection(dir, "skills", func(sec *yaml.Node) error {
		setKey(sec, "paths", list(s.Paths))
		setKey(sec, "active", list(s.Active))
		return nil
	})
}

// readSections decodes the config.yaml in dir into doc, a struct that names
// the sections it wants. A missing file decodes as empty. It returns the
// file's path and contents for error messages and stricter checks.
func readSections(dir string, doc any) (path string, data []byte, err error) {
	path = filepath.Join(dir, BaseFile)
	data, _, _, err = readFile(path)
	if err != nil {
		return path, nil, err
	}
	if err := yaml.Unmarshal(data, doc); err != nil {
		return path, nil, fmt.Errorf("%s: %w", path, err)
	}
	return path, data, nil
}
