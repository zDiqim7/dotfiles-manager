package pathutil

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIsInsideDir(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "teto")
	filesDir := filepath.Join(base, "files")
	sibling := filepath.Join(root, "teto-old")
	home := filepath.Join(root, "home")

	for _, d := range []string{filesDir, sibling, home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	managedFile := filepath.Join(filesDir, ".bashrc")
	siblingFile := filepath.Join(sibling, ".bashrc")
	for _, f := range []string{managedFile, siblingFile} {
		if err := os.WriteFile(f, []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Relative symlink pointing inside baseDir
	relInsideLink := filepath.Join(home, ".bashrc")
	relTarget, err := filepath.Rel(home, managedFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(relTarget, relInsideLink); err != nil {
		t.Fatal(err)
	}

	// Relative symlink pointing to sibling prefix trap (teto-old)
	relTrapLink := filepath.Join(home, ".traprc")
	trapTarget, err := filepath.Rel(home, siblingFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(trapTarget, relTrapLink); err != nil {
		t.Fatal(err)
	}

	// Broken symlink pointing inside baseDir
	brokenManaged := filepath.Join(home, ".broken-managed")
	if err := os.Symlink(filepath.Join(filesDir, "deleted.conf"), brokenManaged); err != nil {
		t.Fatal(err)
	}

	// Broken relative symlink pointing inside baseDir
	brokenManagedRel := filepath.Join(home, ".broken-managed-rel")
	relBrokenTarget, err := filepath.Rel(home, filepath.Join(filesDir, "also-deleted.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(relBrokenTarget, brokenManagedRel); err != nil {
		t.Fatal(err)
	}

	// Broken symlink pointing outside baseDir
	brokenExternal := filepath.Join(home, ".broken-external")
	if err := os.Symlink(filepath.Join(sibling, "deleted.conf"), brokenExternal); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		candidate string
		want      bool
	}{
		{"exact base dir", base, true},
		{"nested managed file", managedFile, true},
		{"prefix trap sibling dir", sibling, false},
		{"prefix trap sibling file", siblingFile, false},
		{"relative symlink inside", relInsideLink, true},
		{"relative symlink prefix trap", relTrapLink, false},
		{"broken managed symlink", brokenManaged, true},
		{"broken relative managed symlink", brokenManagedRel, true},
		{"broken external symlink", brokenExternal, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := IsInsideDir(base, tc.candidate)
			if err != nil {
				t.Fatalf("IsInsideDir(%q, %q) unexpected error: %v", base, tc.candidate, err)
			}
			if got != tc.want {
				t.Fatalf("IsInsideDir(%q, %q) = %v, want %v", base, tc.candidate, got, tc.want)
			}
		})
	}
}

func TestIsInsideDirSymlinkLoopFailsSafely(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "managed")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(root, "loop-a")
	second := filepath.Join(root, "loop-b")
	if err := os.Symlink(second, first); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(first, second); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := IsInsideDir(base, first)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected a symlink-loop error")
		}
	case <-time.After(time.Second):
		t.Fatal("IsInsideDir hung while resolving a symlink loop")
	}
}
