package pathutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const maxSymlinkDepth = 40

// IsInsideDir reports whether candidate (or its resolved symlink target, even if broken)
// resides strictly inside or equal to baseDir.
//
// It never uses strings.HasPrefix on raw paths, avoiding sibling-prefix traps such as
// "/home/user/.local/share/teto-old" matching "/home/user/.local/share/teto".
func IsInsideDir(baseDir, candidate string) (bool, error) {
	resolvedBase, err := resolveWithExistingParent(baseDir)
	if err != nil {
		return false, fmt.Errorf("resolve base dir %q: %w", baseDir, err)
	}

	resolvedCandidate, err := resolveCandidate(candidate)
	if err != nil {
		return false, fmt.Errorf("resolve candidate %q: %w", candidate, err)
	}

	rel, err := filepath.Rel(resolvedBase, resolvedCandidate)
	if err != nil {
		return false, fmt.Errorf("compute relative path from %q to %q: %w", resolvedBase, resolvedCandidate, err)
	}

	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false, nil
	}
	return true, nil
}

func resolveCandidate(candidate string) (string, error) {
	abs, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	cur := filepath.Clean(abs)

	for i := 0; i < maxSymlinkDepth; i++ {
		fi, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return resolveWithExistingParent(cur)
			}
			return "", err
		}

		if fi.Mode()&os.ModeSymlink == 0 {
			return filepath.EvalSymlinks(cur)
		}

		target, err := os.Readlink(cur)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(cur), target)
		}
		cur = filepath.Clean(target)
	}

	return "", fmt.Errorf("too many levels of symbolic links resolving %q", candidate)
}

// resolveWithExistingParent resolves the deepest existing ancestor of p with
// filepath.EvalSymlinks and rejoins any missing trailing path segments.
func resolveWithExistingParent(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	cur := filepath.Clean(abs)

	var tail []string
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}

		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}
