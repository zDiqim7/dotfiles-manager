// Package core contains pure, read-only planning logic.
package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"teto/internal/config"
	"teto/internal/pathutil"
)

type State string

const (
	StateAbsent               State = "absent"
	StateManagedSymlink       State = "managed_symlink"
	StateBrokenManagedSymlink State = "broken_managed_symlink"
	StateExternalSymlink      State = "external_symlink"
	StateRegularFile          State = "regular_file"
	StateDirectory            State = "directory"
)

type Action string

const (
	ActionCreate   Action = "create"
	ActionLinked   Action = "linked"
	ActionConflict Action = "conflict"
	ActionClean    Action = "clean"
)

type PlanAction struct {
	Action Action `json:"action"`
	State  State  `json:"state"`
	Source string `json:"source"`
	Target string `json:"target"`
	Reason string `json:"reason"`
}

type Summary struct {
	Create   int `json:"create"`
	Linked   int `json:"linked"`
	Conflict int `json:"conflict"`
	Clean    int `json:"clean"`
}

type Plan struct {
	SourceDir string       `json:"-"`
	TargetDir string       `json:"-"`
	Actions   []PlanAction `json:"actions"`
	Summary   Summary      `json:"summary"`
}

// BuildPlan inspects the source and target trees without changing the filesystem.
func BuildPlan(cfg *config.Config) (*Plan, error) {
	if cfg == nil {
		return nil, fmt.Errorf("configuration is required")
	}

	repoDir, err := filepath.Abs(cfg.SourceDir)
	if err != nil {
		return nil, fmt.Errorf("resolve source directory: %w", err)
	}
	repoDir, err = filepath.EvalSymlinks(repoDir)
	if err != nil {
		return nil, fmt.Errorf("resolve source directory %q: %w", cfg.SourceDir, err)
	}
	sourceDir, err := filepath.EvalSymlinks(filepath.Join(repoDir, "files"))
	if err != nil {
		return nil, fmt.Errorf("resolve source files directory %q: %w", filepath.Join(cfg.SourceDir, "files"), err)
	}
	targetDir, err := filepath.Abs(cfg.TargetDir)
	if err != nil {
		return nil, fmt.Errorf("resolve target directory: %w", err)
	}
	if resolved, resolveErr := filepath.EvalSymlinks(targetDir); resolveErr == nil {
		targetDir = resolved
	} else if !errors.Is(resolveErr, os.ErrNotExist) {
		return nil, fmt.Errorf("resolve target directory %q: %w", cfg.TargetDir, resolveErr)
	}

	info, err := os.Lstat(sourceDir)
	if err != nil {
		return nil, fmt.Errorf("read source directory %q: %w", cfg.SourceDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("source path %q is not a directory", cfg.SourceDir)
	}

	for _, pattern := range cfg.Ignore {
		if _, err := filepath.Match(pattern, ""); err != nil {
			return nil, fmt.Errorf("invalid ignore pattern %q: %w", pattern, err)
		}
	}

	plan := &Plan{
		SourceDir: sourceDir,
		TargetDir: targetDir,
		Actions:   make([]PlanAction, 0),
	}
	actionsByTarget := make(map[string]PlanAction)

	err = filepath.WalkDir(sourceDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("walk source path %q: %w", path, walkErr)
		}
		if path == sourceDir {
			return nil
		}
		rel, err := filepath.Rel(sourceDir, path)
		if err != nil {
			return fmt.Errorf("map source path %q: %w", path, err)
		}
		ignored, err := ignoredPath(rel, cfg.Ignore)
		if err != nil {
			return err
		}
		if ignored {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}

		targetPath := filepath.Join(targetDir, rel)
		action, err := classifySourceTarget(sourceDir, path, targetPath)
		if err != nil {
			return err
		}
		if action.Action == ActionClean {
			if _, exists := actionsByTarget[targetPath]; !exists {
				actionsByTarget[targetPath] = action
			}
			return nil
		}
		actionsByTarget[targetPath] = action
		return nil
	})
	if err != nil {
		return nil, err
	}

	skipDirs, err := targetSkipDirs(targetDir, sourceDir, cfg.BackupDir)
	if err != nil {
		return nil, err
	}
	targetInfo, targetErr := os.Lstat(targetDir)
	if targetErr == nil && !targetInfo.IsDir() {
		return nil, fmt.Errorf("target path %q is not a directory", cfg.TargetDir)
	}
	if targetErr == nil {
		err = filepath.WalkDir(targetDir, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return fmt.Errorf("walk target path %q: %w", path, walkErr)
			}
			if path == targetDir {
				for _, skipDir := range skipDirs {
					if skipDir == targetDir {
						return filepath.SkipDir
					}
				}
				return nil
			}
			if entry.IsDir() {
				for _, skipDir := range skipDirs {
					inside, err := pathutil.IsInsideDir(skipDir, path)
					if err != nil {
						return fmt.Errorf("check excluded target directory %q: %w", path, err)
					}
					if inside {
						return filepath.SkipDir
					}
				}
				return nil
			}

			info, err := os.Lstat(path)
			if err != nil {
				return fmt.Errorf("inspect target path %q: %w", path, err)
			}
			if info.Mode()&os.ModeSymlink == 0 {
				return nil
			}
			state, linkTarget, err := classifySymlink(sourceDir, path)
			if err != nil {
				return err
			}
			if state != StateBrokenManagedSymlink {
				return nil
			}
			if _, exists := actionsByTarget[path]; !exists {
				actionsByTarget[path] = PlanAction{
					Action: ActionClean,
					State:  StateBrokenManagedSymlink,
					Source: linkTarget,
					Target: path,
					Reason: "broken managed symlink",
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	} else if !errors.Is(targetErr, os.ErrNotExist) {
		return nil, fmt.Errorf("read target directory %q: %w", cfg.TargetDir, targetErr)
	}

	for _, action := range actionsByTarget {
		plan.Actions = append(plan.Actions, action)
		switch action.Action {
		case ActionCreate:
			plan.Summary.Create++
		case ActionLinked:
			plan.Summary.Linked++
		case ActionConflict:
			plan.Summary.Conflict++
		case ActionClean:
			plan.Summary.Clean++
		}
	}
	sort.Slice(plan.Actions, func(i, j int) bool {
		return plan.Actions[i].Target < plan.Actions[j].Target
	})
	return plan, nil
}

func classifySourceTarget(sourceDir, sourcePath, targetPath string) (PlanAction, error) {
	state, err := lstatState(sourceDir, targetPath)
	if err != nil {
		return PlanAction{}, err
	}
	action := PlanAction{State: state, Source: sourcePath, Target: targetPath}
	switch state {
	case StateAbsent:
		action.Action = ActionCreate
	case StateManagedSymlink:
		resolvedTarget, err := filepath.EvalSymlinks(targetPath)
		if err != nil {
			return PlanAction{}, fmt.Errorf("resolve managed link %q: %w", targetPath, err)
		}
		resolvedSource, err := filepath.EvalSymlinks(sourcePath)
		if err != nil {
			return PlanAction{}, fmt.Errorf("resolve source file %q: %w", sourcePath, err)
		}
		if resolvedTarget == resolvedSource {
			action.Action = ActionLinked
			action.Reason = "already linked"
			return action, nil
		}
		action.Action = ActionConflict
		action.Reason = "points to a different managed file"
	case StateBrokenManagedSymlink:
		linkTarget, err := readLinkTarget(targetPath)
		if err != nil {
			return PlanAction{}, err
		}
		action.Action = ActionClean
		action.Source = linkTarget
		action.Reason = "broken managed symlink"
	case StateExternalSymlink:
		action.Action = ActionConflict
		action.Reason = "external symlink exists"
	case StateRegularFile:
		action.Action = ActionConflict
		action.Reason = "regular file exists; use --force"
	case StateDirectory:
		action.Action = ActionConflict
		action.Reason = "directory exists"
	default:
		return PlanAction{}, fmt.Errorf("unsupported target state %q for %q", state, targetPath)
	}
	return action, nil
}

func lstatState(sourceDir, targetPath string) (State, error) {
	info, err := os.Lstat(targetPath)
	if errors.Is(err, os.ErrNotExist) {
		return StateAbsent, nil
	}
	if err != nil {
		return "", fmt.Errorf("inspect target %q: %w", targetPath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		state, _, err := classifySymlink(sourceDir, targetPath)
		return state, err
	}
	if info.IsDir() {
		return StateDirectory, nil
	}
	return StateRegularFile, nil
}

func classifySymlink(sourceDir, linkPath string) (State, string, error) {
	inside, err := pathutil.IsInsideDir(sourceDir, linkPath)
	if err != nil {
		return "", "", fmt.Errorf("resolve symlink %q: %w", linkPath, err)
	}
	linkTarget, err := readLinkTarget(linkPath)
	if err != nil {
		return "", "", err
	}
	resolvedTarget, resolveErr := filepath.EvalSymlinks(linkPath)
	if inside {
		if errors.Is(resolveErr, os.ErrNotExist) {
			return StateBrokenManagedSymlink, linkTarget, nil
		}
		if resolveErr != nil {
			return "", "", fmt.Errorf("resolve managed symlink %q: %w", linkPath, resolveErr)
		}
		return StateManagedSymlink, resolvedTarget, nil
	}
	return StateExternalSymlink, linkTarget, nil
}

func readLinkTarget(linkPath string) (string, error) {
	target, err := os.Readlink(linkPath)
	if err != nil {
		return "", fmt.Errorf("read symlink %q: %w", linkPath, err)
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(linkPath), target)
	}
	absolute, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("resolve symlink target for %q: %w", linkPath, err)
	}
	return filepath.Clean(absolute), nil
}

func targetSkipDirs(targetDir, sourceDir, backupDir string) ([]string, error) {
	var skip []string
	for _, candidate := range []string{sourceDir, backupDir} {
		if candidate == "" {
			continue
		}
		inside, err := pathutil.IsInsideDir(targetDir, candidate)
		if err != nil {
			return nil, fmt.Errorf("resolve excluded directory %q: %w", candidate, err)
		}
		if inside {
			resolved, err := filepath.Abs(candidate)
			if err != nil {
				return nil, err
			}
			if evaluated, evalErr := filepath.EvalSymlinks(resolved); evalErr == nil {
				resolved = evaluated
			}
			skip = append(skip, filepath.Clean(resolved))
		}
	}
	return skip, nil
}

func ignoredPath(rel string, patterns []string) (bool, error) {
	normalized := filepath.ToSlash(rel)
	for _, pattern := range patterns {
		pattern = filepath.ToSlash(pattern)
		if strings.Contains(pattern, "/") {
			matched, err := filepath.Match(pattern, normalized)
			if err != nil {
				return false, fmt.Errorf("invalid ignore pattern %q: %w", pattern, err)
			}
			if matched {
				return true, nil
			}
			continue
		}
		for _, component := range strings.Split(normalized, "/") {
			matched, err := filepath.Match(pattern, component)
			if err != nil {
				return false, fmt.Errorf("invalid ignore pattern %q: %w", pattern, err)
			}
			if matched {
				return true, nil
			}
		}
	}
	return false, nil
}
