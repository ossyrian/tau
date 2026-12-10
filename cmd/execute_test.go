package cmd

import (
	"slices"
	"testing"
)

func TestBuildTagDefaultsToTAUIMAGE(t *testing.T) {
	h := newHarness(t, "", "")
	h.env["TAU_IMAGE"] = "tau:test"
	h.app.Run([]string{"build"})
	if b := h.builds(); len(b) != 1 || !has(b[0], "-t", "tau:test") {
		t.Errorf("builds %v", b)
	}
}

func has(args []string, seq ...string) bool {
	for i := 0; i+len(seq) <= len(args); i++ {
		if slices.Equal(args[i:i+len(seq)], seq) {
			return true
		}
	}
	return false
}
