package config

import (
	"fmt"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// LoadRules reads the "rules" key of config.yaml in dir: the host directory
// of rules that apply in every repo. It is empty when the key is missing.
//
//	rules: ~/dev/skills/rules
func LoadRules(dir string) (string, error) {
	path := filepath.Join(dir, BaseFile)
	data, _, _, err := readOptional(path)
	if err != nil {
		return "", err
	}
	var doc struct {
		Rules yaml.Node `yaml:"rules"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if doc.Rules.Kind == 0 || doc.Rules.Tag == "!!null" {
		return "", nil
	}
	if doc.Rules.Kind != yaml.ScalarNode || doc.Rules.Value == "" {
		return "", fmt.Errorf("%s: rules must be the path of a directory", path)
	}
	return doc.Rules.Value, nil
}
