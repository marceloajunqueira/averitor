package workspaces

import "testing"

func TestParseBoot(t *testing.T) {
	for in, want := range map[string][2]string{
		"agent\n---\ninstalling\n": {"agent", "installing"},
		"repo\n---\ndone\n":        {"repo", ""},
		"\n---\n":                  {"", ""},
		"Ruim Step\n---\nfailed":   {"", "failed"},
	} {
		if step, deps := parseBoot(in); step != want[0] || deps != want[1] {
			t.Errorf("%q = %q, %q; esperava %v", in, step, deps, want)
		}
	}
}
