// Package fsops contains filesystem mutation primitives.
package fsops

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"teto/internal/config"
	"teto/internal/pathutil"
)

type InitOptions struct{ DryRun bool }

func EnsureInit(cfg *config.Config, opts InitOptions) error {
	if cfg == nil {
		return fmt.Errorf("configuration is required")
	}
	repoDir, err := filepath.Abs(cfg.SourceDir)
	if err != nil {
		return err
	}
	filesDir := filepath.Join(repoDir, "files")
	configDir := filepath.Join(cfg.TargetDir, ".config", "teto")
	if envConfig := os.Getenv("XDG_CONFIG_HOME"); envConfig != "" {
		configDir = filepath.Join(envConfig, "teto")
	}
	configPath := filepath.Join(configDir, "config.toml")
	if opts.DryRun {
		return nil
	}
	if err := os.MkdirAll(filesDir, 0o755); err != nil {
		return fmt.Errorf("create source directory %q: %w", filesDir, err)
	}
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return fmt.Errorf("create config directory %q: %w", configDir, err)
	}
	if _, err := os.Lstat(configPath); errors.Is(err, os.ErrNotExist) {
		starter := "# teto v0.2\n# source_dir, target_dir, backup_dir, and ignore may be set here.\n"
		if err := os.WriteFile(configPath, []byte(starter), 0o644); err != nil {
			return fmt.Errorf("create starter config %q: %w", configPath, err)
		}
	} else if err != nil {
		return fmt.Errorf("inspect starter config %q: %w", configPath, err)
	}
	return nil
}

func MoveFile(src, dst string) error {
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("inspect source %q: %w", src, err)
	}
	if srcInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to move symlink %q", src)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	err = os.Rename(src, dst)
	if err == nil {
		return nil
	}
	if !errors.Is(err, syscall.EXDEV) {
		return fmt.Errorf("rename %q to %q: %w", src, dst, err)
	}
	return copyAndRemove(src, dst)
}

func copyAndRemove(src, dst string) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer srcFile.Close()
	srcInfo, err := srcFile.Stat()
	if err != nil {
		return err
	}
	dstFile, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, srcInfo.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dstFile, srcFile)
	closeErr := dstFile.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	dstInfo, err := os.Open(dst)
	if err != nil {
		return err
	}
	dstStat, err := dstInfo.Stat()
	dstInfo.Close()
	if err != nil {
		return err
	}
	if dstStat.Size() != srcInfo.Size() {
		return fmt.Errorf("copy verification failed for %q: size mismatch", dst)
	}
	if err := os.Chmod(dst, srcInfo.Mode().Perm()); err != nil {
		return err
	}
	return os.Remove(src)
}

func BackupTarget(target, targetDir, backupDir, timestamp, sourceDir string) (string, error) {
	info, err := os.Lstat(target)
	if err != nil {
		return "", fmt.Errorf("inspect target %q: %w", target, err)
	}
	rel, err := filepath.Rel(targetDir, target)
	if err != nil {
		return "", err
	}
	dest := filepath.Join(backupDir, timestamp, rel)
	if info.IsDir() {
		return "", fmt.Errorf("refusing to overwrite directory %q; move it manually", target)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		inside, err := pathutil.IsInsideDir(sourceDir, target)
		if err != nil {
			return "", err
		}
		if inside {
			if err := os.Remove(target); err != nil {
				return "", err
			}
			return "", nil
		}
		linkTarget, err := os.Readlink(target)
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return "", err
		}
		if err := os.Symlink(linkTarget, dest); err != nil {
			return "", err
		}
		if got, err := os.Readlink(dest); err != nil || got != linkTarget {
			return "", fmt.Errorf("verify backed-up symlink %q", dest)
		}
		if err := os.Remove(target); err != nil {
			return "", err
		}
		return dest, nil
	}
	if err := MoveFile(target, dest); err != nil {
		return "", err
	}
	return dest, nil
}

func ReplaceWithSymlink(sourceAbs, targetAbs string) error {
	if err := os.MkdirAll(filepath.Dir(targetAbs), 0o755); err != nil {
		return err
	}
	if err := os.Symlink(sourceAbs, targetAbs); err != nil {
		return err
	}
	link, err := os.Readlink(targetAbs)
	if err != nil {
		return err
	}
	if filepath.Clean(link) != filepath.Clean(sourceAbs) {
		return fmt.Errorf("verify symlink %q: target mismatch", targetAbs)
	}
	return nil
}

func RemoveBrokenManagedSymlink(sourceDir, target string) error {
	inside, err := pathutil.IsInsideDir(sourceDir, target)
	if err != nil {
		return err
	}
	if !inside {
		return fmt.Errorf("TOCTOU refusal: %q is no longer inside source %q", target, sourceDir)
	}
	info, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("TOCTOU refusal: %q changed from broken managed symlink", target)
	}
	return os.Remove(target)
}

func ApplyCreate(sourceAbs, targetAbs string) error {
	if _, err := os.Lstat(targetAbs); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return fmt.Errorf("TOCTOU refusal: target %q appeared since planning", targetAbs)
		}
		return err
	}
	return ReplaceWithSymlink(sourceAbs, targetAbs)
}
