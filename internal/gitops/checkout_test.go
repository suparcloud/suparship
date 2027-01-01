package gitops

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMigrationCheckoutLinks(t *testing.T) {
	for _, tc := range []struct {
		link, sub string
		blocked   bool
	}{
		{".claude/skills/tool", "", false},
		{".claude/skills/tool", ".claude/skills", true},
		{".claude", "", true},
		{"envs/staging/app", "", true},
		{"deploy/.suparship/releases", "deploy", true},
	} {
		dir := t.TempDir()
		file := filepath.Join(dir, tc.link)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(t.TempDir(), file); err != nil {
			t.Fatal(err)
		}
		p := Publisher{cfg: PublisherConfig{SubPath: tc.sub}}
		err := p.checkCheckout(dir)
		if (err != nil) != tc.blocked || (tc.blocked && !errors.Is(err, ErrMigrationLink)) {
			t.Errorf("link %s subpath %q: %v", tc.link, tc.sub, err)
		}
	}
}
