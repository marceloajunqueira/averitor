package providers

import (
	"strings"
	"testing"
)

func TestValidMountPath(t *testing.T) {
	ok := []string{"/", "/app/data", "/var/lib/data.v2", "/a/b..c/d", "/" + strings.Repeat("a", 254)}
	bad := []string{"", "app/data", "/app/../etc", "/..", "/a/../b", "/a\x00b", "/" + strings.Repeat("a", 255)}
	for _, p := range ok {
		if !ValidMountPath(p) {
			t.Errorf("%q deveria ser válido", p)
		}
	}
	for _, p := range bad {
		if ValidMountPath(p) {
			t.Errorf("%q deveria ser recusado", p)
		}
	}
}

func TestValidVolumeName(t *testing.T) {
	ok := []string{"a", "data", "abc_123.v2-x", "0vol", strings.Repeat("a", 128)}
	bad := []string{"", "-a", ".a", "_a", "a b", "a/b", "a;b", strings.Repeat("a", 129), "ação"}
	for _, n := range ok {
		if !ValidVolumeName(n) {
			t.Errorf("%q deveria ser válido", n)
		}
	}
	for _, n := range bad {
		if ValidVolumeName(n) {
			t.Errorf("%q deveria ser recusado", n)
		}
	}
}
