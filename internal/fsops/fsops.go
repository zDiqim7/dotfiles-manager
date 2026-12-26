// Package fsops contains filesystem mutation primitives.
package fsops

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"teto/internal/config"
	"teto/internal/core"
	"teto/internal/pathutil"
)

type InitOptions struct{ DryRun bool }
type AddOptions struct{ DryRun bool }

type AddStatus string

const (
	AddStatusAdded  AddStatus = "added"
	AddStatusLinked AddStatus = "linked"
	AddStatusDryRun AddStatus = "add"
)

type AddResult struct {
	Status AddStatus
	Source string
	Target string
}

type AddError struct {
	Code    int
	Message string
	Hint    string
	Cause   error
}

func (e *AddError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return ""
}

func (e *AddError) Unwrap() error { return e.Cause }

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

func sourceFilesDir(cfg *config.Config) string {
	if filepath.Base(filepath.Clean(cfg.SourceDir)) == "files" {
		return filepath.Clean(cfg.SourceDir)
	}
	return filepath.Join(cfg.SourceDir, "files")
}

func sourceRepoDir(cfg *config.Config) string {
	if filepath.Base(filepath.Clean(cfg.SourceDir)) == "files" {
		return filepath.Dir(filepath.Clean(cfg.SourceDir))
	}
	return filepath.Clean(cfg.SourceDir)
}

func AddFile(cfg *config.Config, targetArg string, opts AddOptions) (*AddResult, error) {
	return addFile(cfg, targetArg, opts, os.Symlink)
}

func addFile(cfg *config.Config, targetArg string, opts AddOptions, symlinkFunc func(string, string) error) (*AddResult, error) {
	if cfg == nil {
		return nil, &AddError{Code: 1, Message: "configuration is required", Hint: "Run teto init"}
	}
	repoDir, err := filepath.Abs(sourceRepoDir(cfg))
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot resolve source repository", Hint: "Run teto init", Cause: err}
	}
	filesDir, err := filepath.Abs(sourceFilesDir(cfg))
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot resolve source directory", Hint: "Run teto init", Cause: err}
	}
	if info, err := os.Stat(repoDir); err != nil || !info.IsDir() {
		return nil, &AddError{Code: 1, Message: "dotfiles source directory does not exist", Hint: "Run teto init", Cause: err}
	}
	if info, err := os.Stat(filesDir); err != nil || !info.IsDir() {
		return nil, &AddError{Code: 1, Message: "dotfiles files directory does not exist", Hint: "Run teto init", Cause: err}
	}

	if targetArg == "~" {
		targetArg = cfg.TargetDir
	} else if strings.HasPrefix(targetArg, "~/"+string(os.PathSeparator)) || strings.HasPrefix(targetArg, "~/") {
		targetArg = filepath.Join(cfg.TargetDir, strings.TrimPrefix(targetArg, "~/"))
	}
	targetAbs, err := filepath.Abs(targetArg)
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot resolve target path", Hint: "check the path and try again", Cause: err}
	}
	targetAbs = filepath.Clean(targetAbs)
	targetReal, err := filepath.Abs(cfg.TargetDir)
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot resolve target directory", Hint: "check target_dir configuration", Cause: err}
	}
	if evaluated, evalErr := filepath.EvalSymlinks(targetReal); evalErr == nil {
		targetReal = evaluated
	}
	relTarget, err := filepath.Rel(targetReal, targetAbs)
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot validate target path", Hint: "check path permissions", Cause: err}
	}
	inside := relTarget != ".." && !strings.HasPrefix(relTarget, ".."+string(os.PathSeparator))
	if !inside {
		return nil, &AddError{Code: 1, Message: "target is outside target_dir", Hint: "choose a file inside your target directory"}
	}
	for _, reserved := range []string{filesDir, cfg.BackupDir} {
		if reserved == "" {
			continue
		}
		reservedAbs, err := filepath.Abs(reserved)
		if err == nil {
			relReserved, err := filepath.Rel(reservedAbs, targetAbs)
			if err == nil && relReserved != ".." && !strings.HasPrefix(relReserved, ".."+string(os.PathSeparator)) {
				return nil, &AddError{Code: 1, Message: "target is inside source or backup directory", Hint: "add files from target_dir only"}
			}
		}
	}

	parentReal := filepath.Dir(targetAbs)
	if evaluated, evalErr := filepath.EvalSymlinks(parentReal); evalErr == nil {
		parentReal = evaluated
	}
	rel, err := filepath.Rel(targetReal, filepath.Join(parentReal, filepath.Base(targetAbs)))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return nil, &AddError{Code: 1, Message: "target is outside target_dir", Hint: "choose a file inside your target directory", Cause: err}
	}
	for _, pattern := range cfg.Ignore {
		matched, err := ignoreMatches(rel, pattern)
		if err != nil {
			return nil, &AddError{Code: 1, Message: "invalid ignore pattern", Hint: "check ignore configuration", Cause: err}
		}
		if matched {
			return nil, &AddError{Code: 1, Message: "target is ignored by teto", Hint: "remove the ignore pattern before adding this file"}
		}
	}
	dstAbs := filepath.Join(filesDir, rel)

	info, err := os.Lstat(targetAbs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, &AddError{Code: 1, Message: "file does not exist", Hint: "check the path and try again"}
	}
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot inspect target", Hint: "check path permissions", Cause: err}
	}
	if info.IsDir() {
		return nil, &AddError{Code: 1, Message: "directory cannot be added", Hint: "add files inside the directory individually"}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		resolvedTarget, resolveErr := filepath.EvalSymlinks(targetAbs)
		resolvedDst, dstErr := filepath.EvalSymlinks(dstAbs)
		if dstErr == nil && resolvedDst == resolvedTarget {
			return &AddResult{Status: AddStatusLinked, Source: dstAbs, Target: targetAbs}, nil
		}
		if errors.Is(resolveErr, os.ErrNotExist) {
			return nil, &AddError{Code: 1, Message: "broken managed symlink cannot be added", Hint: "Run teto clean"}
		}
		insideSource, insideErr := pathutil.IsInsideDir(filesDir, targetAbs)
		if insideErr == nil && insideSource {
			return nil, &AddError{Code: 1, Message: "symlink points to a different managed file", Hint: "inspect the symlink with teto plan"}
		}
		return nil, &AddError{Code: 1, Message: "external symlink cannot be added", Hint: "replace it with a regular file first"}
	}

	if _, err := os.Lstat(dstAbs); err == nil {
		return nil, &AddError{Code: 3, Message: "destination already exists in source repository", Hint: "inspect conflicts with teto plan"}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, &AddError{Code: 1, Message: "cannot inspect destination", Hint: "check source directory permissions", Cause: err}
	}
	if opts.DryRun {
		return &AddResult{Status: AddStatusDryRun, Source: dstAbs, Target: targetAbs}, nil
	}
	if err := os.MkdirAll(filepath.Dir(dstAbs), 0o755); err != nil {
		return nil, &AddError{Code: 1, Message: "cannot create source parent directory", Hint: "check source directory permissions", Cause: err}
	}
	if err := MoveFile(targetAbs, dstAbs); err != nil {
		return nil, &AddError{Code: 1, Message: "failed to move file into source repository", Hint: "check source and target permissions", Cause: err}
	}
	if err := symlinkFunc(dstAbs, targetAbs); err != nil {
		if rollbackErr := MoveFile(dstAbs, targetAbs); rollbackErr != nil {
			return nil, &AddError{Code: 1, Message: "failed to create symlink; rollback also failed", Hint: "restore the file manually and check target permissions", Cause: fmt.Errorf("%v; rollback: %w", err, rollbackErr)}
		}
		return nil, &AddError{Code: 1, Message: "failed to create symlink; original file restored", Hint: "check target permissions and rerun teto add", Cause: err}
	}
	if got, err := os.Readlink(targetAbs); err != nil || filepath.Clean(got) != filepath.Clean(dstAbs) {
		return nil, &AddError{Code: 1, Message: "symlink verification failed", Hint: "check the target path and rerun teto add"}
	}
	return &AddResult{Status: AddStatusAdded, Source: dstAbs, Target: targetAbs}, nil
}

func ignoreMatches(rel, pattern string) (bool, error) {
	rel = filepath.ToSlash(rel)
	pattern = filepath.ToSlash(pattern)
	if strings.Contains(pattern, "/") {
		return filepath.Match(pattern, rel)
	}
	for _, component := range strings.Split(rel, "/") {
		matched, err := filepath.Match(pattern, component)
		if err != nil {
			return false, err
		}
		if matched {
			return true, nil
		}
	}
	return false, nil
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

type CleanOptions struct {
	DryRun bool
}

type CleanResult struct {
	Actions []core.PlanAction
	DryRun  bool
	Noop    bool
}

func CleanBrokenLinks(cfg *config.Config, opts CleanOptions) (*CleanResult, error) {
	if cfg == nil {
		return nil, fmt.Errorf("configuration is required")
	}
	plan, err := core.BuildPlan(cfg)
	if err != nil {
		return nil, err
	}
	result := &CleanResult{Actions: make([]core.PlanAction, 0), DryRun: opts.DryRun}
	for _, action := range plan.Actions {
		if action.Action == core.ActionClean {
			result.Actions = append(result.Actions, action)
		}
	}
	if len(result.Actions) == 0 {
		result.Noop = true
		return result, nil
	}
	if opts.DryRun {
		return result, nil
	}
	for _, action := range result.Actions {
		if err := RemoveBrokenManagedSymlink(plan.SourceDir, action.Target); err != nil {
			return nil, err
		}
	}
	return result, nil
}

type RestoreOptions struct {
	DryRun bool
}

type RestoreResult struct {
	Source string
	Target string
	DryRun bool
}

func RestoreFile(cfg *config.Config, targetArg string, opts RestoreOptions) (*RestoreResult, error) {
	if cfg == nil {
		return nil, &AddError{Code: 1, Message: "configuration is required", Hint: "Run teto init"}
	}
	filesDir, err := filepath.Abs(sourceFilesDir(cfg))
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot resolve source directory", Hint: "Run teto init", Cause: err}
	}
	if info, err := os.Stat(filesDir); err != nil || !info.IsDir() {
		return nil, &AddError{Code: 1, Message: "dotfiles files directory does not exist", Hint: "Run teto init", Cause: err}
	}
	if targetArg == "~" {
		targetArg = cfg.TargetDir
	} else if strings.HasPrefix(targetArg, "~/"+string(os.PathSeparator)) || strings.HasPrefix(targetArg, "~/") {
		targetArg = filepath.Join(cfg.TargetDir, strings.TrimPrefix(targetArg, "~/"))
	}
	targetAbs, err := filepath.Abs(targetArg)
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot resolve target path", Hint: "check the path and try again", Cause: err}
	}
	targetAbs = filepath.Clean(targetAbs)
	targetDirAbs, err := filepath.Abs(cfg.TargetDir)
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot resolve target directory", Hint: "check target_dir configuration", Cause: err}
	}
	targetParentAbs := filepath.Dir(targetAbs)
	inside, err := pathutil.IsInsideDir(targetDirAbs, targetParentAbs)
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot validate target path", Hint: "check target directory permissions", Cause: err}
	}
	if !inside {
		return nil, &AddError{Code: 1, Message: "target is outside target_dir", Hint: "choose a managed symlink inside target_dir"}
	}
	if targetAbs == filepath.Clean(targetDirAbs) {
		return nil, &AddError{Code: 1, Message: "target is outside target_dir", Hint: "choose a managed symlink inside target_dir"}
	}
	info, err := os.Lstat(targetAbs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, &AddError{Code: 1, Message: "file does not exist", Hint: "check the path and try again"}
	}
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot inspect target", Hint: "check path permissions", Cause: err}
	}
	if info.IsDir() {
		return nil, &AddError{Code: 1, Message: "directory cannot be restored", Hint: "restore only managed files"}
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return nil, &AddError{Code: 1, Message: "target is a regular file; refusing to overwrite", Hint: "Inspect the file or run teto plan to compare it against the repo copy."}
	}

	linkText, err := os.Readlink(targetAbs)
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot read managed symlink", Hint: "check the symlink and rerun", Cause: err}
	}
	if !filepath.IsAbs(linkText) {
		linkText = filepath.Join(filepath.Dir(targetAbs), linkText)
	}
	sourceAbs, err := filepath.Abs(linkText)
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot resolve managed symlink", Hint: "check the symlink target", Cause: err}
	}
	insideSource, err := pathutil.IsInsideDir(filesDir, sourceAbs)
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot validate managed symlink", Hint: "check source permissions", Cause: err}
	}
	if !insideSource {
		return nil, &AddError{Code: 1, Message: "external symlink cannot be restored", Hint: "replace it with a managed file first"}
	}
	resolvedSource, err := filepath.EvalSymlinks(sourceAbs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, &AddError{Code: 1, Message: "broken managed symlink cannot be restored", Hint: "Run teto clean"}
	}
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot resolve managed symlink source", Hint: "check source permissions", Cause: err}
	}
	sourceInfo, err := os.Lstat(resolvedSource)
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot inspect managed source", Hint: "check source permissions", Cause: err}
	}
	if sourceInfo.IsDir() {
		return nil, &AddError{Code: 1, Message: "managed source is a directory", Hint: "restore only managed files"}
	}
	if sourceInfo.Mode()&os.ModeSymlink != 0 {
		return nil, &AddError{Code: 1, Message: "managed source is not a regular file", Hint: "check the source file"}
	}
	if opts.DryRun {
		return &RestoreResult{Source: resolvedSource, Target: targetAbs, DryRun: true}, nil
	}

	tmp, err := os.CreateTemp(filepath.Dir(targetAbs), ".teto-restore-*")
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot create restore temporary file", Hint: "check target directory permissions", Cause: err}
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			tmp.Close()
			os.Remove(tmpPath)
		}
	}()
	source, err := os.Open(resolvedSource)
	if err != nil {
		return nil, &AddError{Code: 1, Message: "cannot open managed source", Hint: "check source permissions", Cause: err}
	}
	_, copyErr := io.Copy(tmp, source)
	source.Close()
	if copyErr != nil {
		return nil, &AddError{Code: 1, Message: "cannot copy managed source", Hint: "check source and target permissions", Cause: copyErr}
	}
	if err := tmp.Chmod(sourceInfo.Mode().Perm()); err != nil {
		return nil, &AddError{Code: 1, Message: "cannot preserve managed source mode", Hint: "check target directory permissions", Cause: err}
	}
	if err := tmp.Sync(); err != nil {
		return nil, &AddError{Code: 1, Message: "cannot sync restored file", Hint: "check target directory permissions", Cause: err}
	}
	if err := tmp.Close(); err != nil {
		return nil, &AddError{Code: 1, Message: "cannot close restored file", Hint: "check target directory permissions", Cause: err}
	}

	currentInfo, err := os.Lstat(targetAbs)
	if err != nil {
		return nil, &AddError{Code: 1, Message: "TOCTOU restore recheck failed", Hint: "rerun teto plan and verify the target", Cause: err}
	}
	if currentInfo.Mode()&os.ModeSymlink == 0 {
		return nil, &AddError{Code: 1, Message: "TOCTOU refusal: target changed from managed symlink", Hint: "rerun restore only after preserving the current file"}
	}
	currentLink, err := os.Readlink(targetAbs)
	if err != nil {
		return nil, &AddError{Code: 1, Message: "TOCTOU restore recheck failed", Hint: "rerun restore and verify the symlink", Cause: err}
	}
	if !filepath.IsAbs(currentLink) {
		currentLink = filepath.Join(filepath.Dir(targetAbs), currentLink)
	}
	currentAbs, err := filepath.Abs(currentLink)
	if err != nil || filepath.Clean(currentAbs) != filepath.Clean(sourceAbs) {
		return nil, &AddError{Code: 1, Message: "TOCTOU refusal: managed symlink changed", Hint: "rerun restore only after verifying the link"}
	}
	if err := os.Rename(tmpPath, targetAbs); err != nil {
		return nil, &AddError{Code: 1, Message: "cannot atomically replace managed symlink", Hint: "check target directory permissions", Cause: err}
	}
	cleanup = false
	return &RestoreResult{Source: resolvedSource, Target: targetAbs}, nil
}
