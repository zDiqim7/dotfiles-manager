package core

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"teto/internal/config"
)

func TestBuildPlanClassifiesStatesIgnoresAndSorts(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "home")
	source := filepath.Join(target, ".local", "share", "teto", "files")
	backup := filepath.Join(target, ".local", "state", "teto", "backups")
	for _, dir := range []string{source, backup} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	for _, rel := range []string{
		"create.txt", "linked.txt", "managed-different.txt", "regular.txt",
		"directory.txt", "external.txt", ".git/config", "nested/.DS_Store", "old.bak",
	} {
		path := filepath.Join(source, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("source"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	makeTargetParents := func(rel string) string {
		t.Helper()
		path := filepath.Join(target, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if err := os.Symlink(filepath.Join(source, "linked.txt"), makeTargetParents("linked.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(source, "create.txt"), makeTargetParents("managed-different.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(makeTargetParents("regular.txt"), []byte("target"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(makeTargetParents("directory.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(root, "outside.txt")
	if err := os.WriteFile(external, []byte("external"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, makeTargetParents("external.txt")); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(filepath.Join(source, "deleted.txt"), filepath.Join(target, ".orphan")); err != nil {
		t.Fatal(err)
	}
	sibling := filepath.Join(root, "teto-old")
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(sibling, "deleted.txt"), filepath.Join(target, ".external-broken")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(source, "backup-deleted.txt"), filepath.Join(backup, "stale-link")); err != nil {
		t.Fatal(err)
	}

	plan, err := BuildPlan(&config.Config{
		SourceDir: filepath.Dir(source),
		TargetDir: target,
		BackupDir: backup,
		Ignore:    []string{".git", ".DS_Store", "*.bak"},
	})
	if err != nil {
		t.Fatal(err)
	}

	states := map[State]bool{}
	targets := make([]string, len(plan.Actions))
	byTarget := map[string]PlanAction{}
	for i, action := range plan.Actions {
		targets[i] = action.Target
		byTarget[filepath.Base(action.Target)] = action
		states[action.State] = true
	}
	sorted := append([]string(nil), targets...)
	sort.Strings(sorted)
	if !reflect.DeepEqual(targets, sorted) {
		t.Fatalf("plan actions not sorted by target: %v", targets)
	}
	for _, state := range []State{
		StateAbsent, StateManagedSymlink, StateBrokenManagedSymlink,
		StateExternalSymlink, StateRegularFile, StateDirectory,
	} {
		if !states[state] {
			t.Errorf("plan did not expose Lstat state %q: %#v", state, states)
		}
	}
	if got := byTarget["create.txt"].Action; got != ActionCreate {
		t.Errorf("create.txt action = %q, want %q", got, ActionCreate)
	}
	if got := byTarget["linked.txt"].Action; got != ActionLinked {
		t.Errorf("linked.txt action = %q, want %q", got, ActionLinked)
	}
	for _, name := range []string{"managed-different.txt", "regular.txt", "directory.txt", "external.txt"} {
		if got := byTarget[name].Action; got != ActionConflict {
			t.Errorf("%s action = %q, want conflict", name, got)
		}
	}
	if got := byTarget[".orphan"].Action; got != ActionClean {
		t.Errorf(".orphan action = %q, want clean", got)
	}
	for _, ignored := range []string{"config", ".DS_Store", "old.bak"} {
		if _, ok := byTarget[ignored]; ok {
			t.Errorf("ignored source path %q appeared in plan", ignored)
		}
	}
	for _, name := range []string{".external-broken", "stale-link"} {
		if _, ok := byTarget[name]; ok {
			t.Errorf("external or backup symlink %q appeared in plan", name)
		}
	}
	if plan.Summary.Create != 1 || plan.Summary.Linked != 1 || plan.Summary.Conflict != 4 || plan.Summary.Clean != 1 {
		t.Errorf("unexpected summary: %+v", plan.Summary)
	}
	for _, action := range plan.Actions {
		if insidePath(source, action.Target) {
			t.Errorf("source tree was scanned as target: %+v", action)
		}
		if insidePath(backup, action.Target) {
			t.Errorf("backup tree was scanned as target: %+v", action)
		}
	}
}

func insidePath(parent, candidate string) bool {
	rel, err := filepath.Rel(parent, candidate)
	return err == nil && (rel == "." || (rel != ".." && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))))
}

func TestBuildPlanRejectsMissingSource(t *testing.T) {
	root := t.TempDir()
	_, err := BuildPlan(&config.Config{
		SourceDir: filepath.Join(root, "missing"),
		TargetDir: filepath.Join(root, "home"),
	})
	if err == nil {
		t.Fatal("expected missing source directory error")
	}
}
