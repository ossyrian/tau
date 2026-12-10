package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// LoadRules reads the "rules" key of config.yaml in dir: the host directory
// of rules that apply in every repo. It is empty when the key is missing.
//
//	rules: ~/dev/skills/rules
func LoadRules(dir string) (string, error) {
	var doc struct {
		Rules yaml.Node `yaml:"rules"`
	}
	path, _, err := readSections(dir, &doc)
	switch {
	case err != nil:
		return "", err
	case doc.Rules.Kind == 0 || isNull(&doc.Rules):
		return "", nil
	case doc.Rules.Kind != yaml.ScalarNode || doc.Rules.Value == "":
		return "", fmt.Errorf("%s: rules must be the path of a directory", path)
	}
	return doc.Rules.Value, nil
}
