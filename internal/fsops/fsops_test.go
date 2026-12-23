package fsops

import (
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

