package fsops

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"teto/internal/config"
)

func TestEnsureInitIdempotentAndPreservesConfig(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	target := filepath.Join(root, "home")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg"))
	cfg := &config.Config{SourceDir: repo, TargetDir: target}
	if err := EnsureInit(cfg, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "xdg", "teto", "config.toml")
	if err := os.WriteFile(configPath, []byte("ignore = [\"*.tmp\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureInit(cfg, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(configPath)
	if err != nil || string(data) != "ignore = [\"*.tmp\"]\n" {
		t.Fatalf("config changed: %q, %v", data, err)
	}
}

func TestEnsureInitDryRunCreatesNothing(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{SourceDir: filepath.Join(root, "repo"), TargetDir: filepath.Join(root, "home")}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg"))
	if err := EnsureInit(cfg, InitOptions{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cfg.SourceDir); !os.IsNotExist(err) {
		t.Fatalf("dry-run created source: %v", err)
	}
}

func TestBackupTargetRegularAndExternalSymlink(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "home")
	sourceDir := filepath.Join(root, "repo", "files")
	backupDir := filepath.Join(root, "backups")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	regular := filepath.Join(targetDir, ".gitconfig")
	if err := os.WriteFile(regular, []byte("same"), 0o640); err != nil {
		t.Fatal(err)
	}
	dest, err := BackupTarget(regular, targetDir, backupDir, "20261221-120000", sourceDir)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "same" {
		t.Fatalf("backup content = %q, %v", data, err)
	}
	external := filepath.Join(targetDir, ".external")
	outside := filepath.Join(root, "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, external); err != nil {
		t.Fatal(err)
	}
	dest, err = BackupTarget(external, targetDir, backupDir, "20261221-120001", sourceDir)
	if err != nil {
		t.Fatal(err)
	}
	link, err := os.Readlink(dest)
	if err != nil || link != outside {
		t.Fatalf("external backup = %q, %v", link, err)
	}
}

func TestBackupTargetRefusesDirectory(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "home")
	target := filepath.Join(targetDir, ".config")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := BackupTarget(target, targetDir, filepath.Join(root, "backups"), "timestamp", filepath.Join(root, "repo", "files")); err == nil {
		t.Fatal("expected directory refusal")
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		t.Fatalf("directory altered: %v", err)
	}
}

func TestRemoveBrokenManagedSymlinkRefusesTOCTOUDrift(t *testing.T) {
	root := t.TempDir()
	sourceDir := filepath.Join(root, "repo", "files")
	target := filepath.Join(root, "home", ".bashrc")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("regular"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RemoveBrokenManagedSymlink(sourceDir, target); err == nil {
		t.Fatal("expected TOCTOU refusal")
	}
}

func TestAddFileMovesNestedAndIsIdempotent(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "home")
	repoDir := filepath.Join(root, "repo")
	filesDir := filepath.Join(repoDir, "files")
	target := filepath.Join(targetDir, ".config", "nano", "nanorc")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("nano"), 0o640); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{SourceDir: repoDir, TargetDir: targetDir, BackupDir: filepath.Join(root, "backups"), Ignore: []string{".git", "*.bak"}}
	result, err := AddFile(cfg, target, AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != AddStatusAdded {
		t.Fatalf("status = %q", result.Status)
	}
	dst := filepath.Join(filesDir, ".config", "nano", "nanorc")
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != "nano" {
		t.Fatalf("moved content = %q, %v", data, err)
	}
	info, err := os.Stat(dst)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("moved mode = %v, %v", info.Mode().Perm(), err)
	}
	link, err := os.Readlink(target)
	if err != nil || filepath.Clean(link) != filepath.Clean(dst) {
		t.Fatalf("symlink = %q, %v", link, err)
	}
	result, err = AddFile(cfg, target, AddOptions{})
	if err != nil || result.Status != AddStatusLinked {
		t.Fatalf("idempotent add = %+v, %v", result, err)
	}
}

func TestAddFileRefusals(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "home")
	repoDir := filepath.Join(root, "repo")
	filesDir := filepath.Join(repoDir, "files")
	backupDir := filepath.Join(root, "backups")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{SourceDir: repoDir, TargetDir: targetDir, BackupDir: backupDir, Ignore: []string{"*.tmp"}}

	if _, err := AddFile(cfg, filepath.Join(targetDir, "missing"), AddOptions{}); err == nil {
		t.Fatal("missing accepted")
	}
	if err := os.Mkdir(filepath.Join(targetDir, "directory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFile(cfg, filepath.Join(targetDir, "directory"), AddOptions{}); err == nil {
		t.Fatal("directory accepted")
	}
	outside := filepath.Join(root, "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFile(cfg, outside, AddOptions{}); err == nil {
		t.Fatal("outside accepted")
	}
	external := filepath.Join(targetDir, "external")
	if err := os.Symlink(outside, external); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFile(cfg, external, AddOptions{}); err == nil {
		t.Fatal("external symlink accepted")
	}
	broken := filepath.Join(targetDir, "broken")
	if err := os.Symlink(filepath.Join(filesDir, "deleted"), broken); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFile(cfg, broken, AddOptions{}); err == nil {
		t.Fatal("broken symlink accepted")
	}
	ignored := filepath.Join(targetDir, "cache.tmp")
	if err := os.WriteFile(ignored, []byte("ignored"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFile(cfg, ignored, AddOptions{}); err == nil {
		t.Fatal("ignored file accepted")
	}
	if _, err := AddFile(cfg, filepath.Join(filesDir, "inside"), AddOptions{}); err == nil {
		t.Fatal("source path accepted")
	}
	target := filepath.Join(targetDir, "conflict")
	dst := filepath.Join(filesDir, "conflict")
	if err := os.WriteFile(target, []byte("target"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("destination"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFile(cfg, target, AddOptions{}); err == nil {
		t.Fatal("existing destination accepted")
	} else {
		var addErr *AddError
		if !errors.As(err, &addErr) || addErr.Code != 3 {
			t.Fatalf("destination error = %#v", err)
		}
	}
}

func TestCopyAndRemoveFallback(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "source")
	dst := filepath.Join(root, "dest")
	if err := os.WriteFile(src, []byte("copy data"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := copyAndRemove(src, dst); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != "copy data" {
		t.Fatalf("copied data = %q, %v", data, err)
	}
	info, err := os.Stat(dst)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("copied mode = %v, %v", info.Mode().Perm(), err)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatalf("source not removed: %v", err)
	}
}

func TestAddRollbackWhenSymlinkFails(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "home")
	repoDir := filepath.Join(root, "repo")
	filesDir := filepath.Join(repoDir, "files")
	target := filepath.Join(targetDir, "bashrc")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("original"), 0o640); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{SourceDir: repoDir, TargetDir: targetDir, BackupDir: filepath.Join(root, "backups")}
	_, err := addFile(cfg, target, AddOptions{}, func(_, _ string) error {
		return errors.New("forced symlink failure")
	})
	if err == nil {
		t.Fatal("expected rollback error")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "original" {
		t.Fatalf("rollback target = %q, %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(filesDir, "bashrc")); !os.IsNotExist(err) {
		t.Fatalf("destination remains after rollback: %v", err)
	}
}

func TestCleanBrokenLinksRemovesOnlyManaged(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "home")
	repoDir := filepath.Join(root, "repo")
	filesDir := filepath.Join(repoDir, "files")
	backupDir := filepath.Join(root, "backups")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{SourceDir: repoDir, TargetDir: targetDir, BackupDir: backupDir}

	managedSource := filepath.Join(filesDir, ".config", "micro", "settings.json")
	managedTarget := filepath.Join(targetDir, ".config", "micro", "settings.json")
	if err := os.MkdirAll(filepath.Dir(managedTarget), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(managedSource, managedTarget); err != nil {
		t.Fatal(err)
	}

	externalBroken := filepath.Join(targetDir, ".oldrc")
	if err := os.Symlink(filepath.Join(root, "teto-old", "files", ".oldrc"), externalBroken); err != nil {
		t.Fatal(err)
	}

	validSource := filepath.Join(filesDir, ".bashrc")
	validTarget := filepath.Join(targetDir, ".bashrc")
	if err := os.WriteFile(validSource, []byte("bash"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(validSource, validTarget); err != nil {
		t.Fatal(err)
	}

	regularTarget := filepath.Join(targetDir, ".profile")
	if err := os.WriteFile(regularTarget, []byte("profile"), 0o644); err != nil {
		t.Fatal(err)
	}

	preview, err := CleanBrokenLinks(cfg, CleanOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Noop || !preview.DryRun || len(preview.Actions) != 1 || preview.Actions[0].Target != managedTarget {
		t.Fatalf("unexpected clean preview: %+v", preview)
	}
	if _, err := os.Lstat(managedTarget); err != nil {
		t.Fatalf("dry-run removed target: %v", err)
	}

	result, err := CleanBrokenLinks(cfg, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Noop || result.DryRun || len(result.Actions) != 1 || result.Actions[0].Target != managedTarget {
		t.Fatalf("unexpected clean result: %+v", result)
	}
	if _, err := os.Lstat(managedTarget); !os.IsNotExist(err) {
		t.Fatalf("managed broken symlink remains: %v", err)
	}
	if _, err := os.Lstat(externalBroken); err != nil {
		t.Fatalf("external broken symlink was touched: %v", err)
	}
	if _, err := os.Lstat(validTarget); err != nil {
		t.Fatalf("valid managed symlink was touched: %v", err)
	}
	if data, err := os.ReadFile(regularTarget); err != nil || string(data) != "profile" {
		t.Fatalf("regular file was touched: %q, %v", data, err)
	}

	noop, err := CleanBrokenLinks(cfg, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !noop.Noop || len(noop.Actions) != 0 {
		t.Fatalf("expected clean noop, got %+v", noop)
	}
}

func TestCleanRefusesBrokenExternalAndDriftedTarget(t *testing.T) {
	root := t.TempDir()
	sourceDir := filepath.Join(root, "repo", "files")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	externalBroken := filepath.Join(root, "home", ".oldrc")
	if err := os.Symlink(filepath.Join(root, "teto-old", "files", ".oldrc"), externalBroken); err != nil {
		t.Fatal(err)
	}
	if err := RemoveBrokenManagedSymlink(sourceDir, externalBroken); err == nil {
		t.Fatal("expected broken external symlink refusal")
	}
	if _, err := os.Lstat(externalBroken); err != nil {
		t.Fatalf("external broken symlink was touched: %v", err)
	}
}

func TestRestoreFileDryRunAndAtomicReplace(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "home")
	repoDir := filepath.Join(root, "repo")
	filesDir := filepath.Join(repoDir, "files")
	source := filepath.Join(filesDir, ".config", "micro", "settings.json")
	target := filepath.Join(targetDir, ".config", "micro", "settings.json")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	content := []byte("{\"theme\":\"catppuccin\"}\n")
	if err := os.WriteFile(source, content, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(source, target); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{SourceDir: repoDir, TargetDir: targetDir, BackupDir: filepath.Join(root, "backups")}

	dry, err := RestoreFile(cfg, target, RestoreOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !dry.DryRun || dry.Target != target || dry.Source != source {
		t.Fatalf("unexpected dry-run result: %+v", dry)
	}
	if info, err := os.Lstat(target); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("dry-run changed target: %v, %v", info, err)
	}

	result, err := RestoreFile(cfg, target, RestoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if result.DryRun || result.Target != target || result.Source != source {
		t.Fatalf("unexpected restore result: %+v", result)
	}
	info, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		t.Fatalf("restored target is not a regular file: %v", info.Mode())
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("restored mode = %v, want 0640", info.Mode().Perm())
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != string(content) {
		t.Fatalf("restored content = %q, %v", data, err)
	}
	sourceInfo, err := os.Lstat(source)
	if err != nil || sourceInfo.Mode()&os.ModeSymlink != 0 || sourceInfo.Mode().Perm() != 0o640 {
		t.Fatalf("repo source changed: %+v, %v", sourceInfo, err)
	}
	if data, err := os.ReadFile(source); err != nil || string(data) != string(content) {
		t.Fatalf("repo source content changed: %q, %v", data, err)
	}
}

func TestRestoreFileRefusals(t *testing.T) {
	newSetup := func(t *testing.T) (*config.Config, string, string) {
		t.Helper()
		root := t.TempDir()
		targetDir := filepath.Join(root, "home")
		repoDir := filepath.Join(root, "repo")
		filesDir := filepath.Join(repoDir, "files")
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filesDir, 0o755); err != nil {
			t.Fatal(err)
		}
		return &config.Config{SourceDir: repoDir, TargetDir: targetDir, BackupDir: filepath.Join(root, "backups")}, filesDir, root
	}
	expectRefusal := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("expected refusal")
		}
		var addErr *AddError
		if !errors.As(err, &addErr) || addErr.Code != 1 {
			t.Fatalf("expected runtime AddError code 1, got %#v", err)
		}
	}

	t.Run("missing", func(t *testing.T) {
		cfg, _, _ := newSetup(t)
		_, err := RestoreFile(cfg, filepath.Join(cfg.TargetDir, "missing"), RestoreOptions{})
		expectRefusal(t, err)
	})
	t.Run("regular external overwrite", func(t *testing.T) {
		cfg, filesDir, _ := newSetup(t)
		source := filepath.Join(filesDir, ".config", "micro", "settings.json")
		target := filepath.Join(cfg.TargetDir, ".config", "micro", "settings.json")
		if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(source, []byte("repo"), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("edited externally"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := RestoreFile(cfg, target, RestoreOptions{})
		expectRefusal(t, err)
		if data, err := os.ReadFile(target); err != nil || string(data) != "edited externally" {
			t.Fatalf("external overwrite changed: %q, %v", data, err)
		}
	})
	t.Run("directory", func(t *testing.T) {
		cfg, _, _ := newSetup(t)
		target := filepath.Join(cfg.TargetDir, "dir")
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := RestoreFile(cfg, target, RestoreOptions{})
		expectRefusal(t, err)
	})
	t.Run("external symlink", func(t *testing.T) {
		cfg, _, root := newSetup(t)
		outside := filepath.Join(root, "outside")
		if err := os.WriteFile(outside, []byte("outside"), 0o644); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(cfg.TargetDir, "external")
		if err := os.Symlink(outside, target); err != nil {
			t.Fatal(err)
		}
		_, err := RestoreFile(cfg, target, RestoreOptions{})
		expectRefusal(t, err)
		if info, err := os.Lstat(target); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("external symlink changed: %v, %v", info, err)
		}
	})
	t.Run("broken managed symlink", func(t *testing.T) {
		cfg, filesDir, _ := newSetup(t)
		target := filepath.Join(cfg.TargetDir, "broken")
		if err := os.Symlink(filepath.Join(filesDir, "deleted"), target); err != nil {
			t.Fatal(err)
		}
		_, err := RestoreFile(cfg, target, RestoreOptions{})
		expectRefusal(t, err)
		if info, err := os.Lstat(target); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("broken symlink changed: %v, %v", info, err)
		}
	})
	t.Run("outside target_dir", func(t *testing.T) {
		cfg, _, root := newSetup(t)
		outside := filepath.Join(root, "outside")
		if err := os.WriteFile(outside, []byte("outside"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := RestoreFile(cfg, outside, RestoreOptions{})
		expectRefusal(t, err)
	})
	t.Run("symlinked parent escaping target_dir", func(t *testing.T) {
		cfg, filesDir, root := newSetup(t)
		source := filepath.Join(filesDir, "settings.json")
		if err := os.WriteFile(source, []byte("repo"), 0o640); err != nil {
			t.Fatal(err)
		}
		outsideDir := filepath.Join(root, "outside-dir")
		if err := os.MkdirAll(outsideDir, 0o755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(outsideDir, "settings.json")
		if err := os.Symlink(source, target); err != nil {
			t.Fatal(err)
		}
		escape := filepath.Join(cfg.TargetDir, "escape")
		if err := os.Symlink(outsideDir, escape); err != nil {
			t.Fatal(err)
		}
		_, err := RestoreFile(cfg, filepath.Join(escape, "settings.json"), RestoreOptions{})
		expectRefusal(t, err)
		if info, err := os.Lstat(target); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("outside target changed: %v, %v", info, err)
		}
	})
}
