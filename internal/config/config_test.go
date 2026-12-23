package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"teto/internal/exiterr"
)

func TestLoadPrecedence5Layers(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	xdgConfig := filepath.Join(root, "xdg-config")
	xdgData := filepath.Join(root, "xdg-data")
	xdgState := filepath.Join(root, "xdg-state")
	workDir := filepath.Join(root, "project")

	for _, d := range []string{
		filepath.Join(xdgConfig, "teto"),
		workDir,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	makeEnv := func(m map[string]string) func(string) string {
		base := map[string]string{
			"HOME":            home,
			"XDG_CONFIG_HOME": xdgConfig,
			"XDG_DATA_HOME":   xdgData,
			"XDG_STATE_HOME":  xdgState,
		}
		for k, v := range m {
			base[k] = v
		}
		return func(k string) string { return base[k] }
	}

	// Layer 5: XDG defaults
	cfg, err := Load(Options{WorkDir: workDir, Getenv: makeEnv(nil)})
	if err != nil {
		t.Fatalf("layer 5 load error: %v", err)
	}
	if cfg.SourceDir != filepath.Join(xdgData, "teto") {
		t.Fatalf("expected default source %s, got %s", filepath.Join(xdgData, "teto"), cfg.SourceDir)
	}
	if cfg.BackupDir != filepath.Join(xdgState, "teto", "backups") {
		t.Fatalf("expected default backup %s, got %s", filepath.Join(xdgState, "teto", "backups"), cfg.BackupDir)
	}
	if cfg.TargetDir != home {
		t.Fatalf("expected default target %s, got %s", home, cfg.TargetDir)
	}
	if strings.Join(cfg.Ignore, ",") != ".git,.DS_Store,*.bak" {
		t.Fatalf("unexpected default ignore patterns: %v", cfg.Ignore)
	}

	// Layer 4: User config ($XDG_CONFIG_HOME/teto/config.toml)
	userCfgPath := filepath.Join(xdgConfig, "teto", "config.toml")
	writeFile(t, userCfgPath, `
source_dir = "~/from-user-cfg"
target_dir = "/user-target"
backup_dir = "/user-backup"
ignore = [".git", "*.tmp"]
`)
	cfg, err = Load(Options{WorkDir: workDir, Getenv: makeEnv(nil)})
	if err != nil {
		t.Fatalf("layer 4 load error: %v", err)
	}
	if cfg.SourceDir != filepath.Join(home, "from-user-cfg") {
		t.Fatalf("expected user cfg source, got %s", cfg.SourceDir)
	}
	if cfg.TargetDir != "/user-target" {
		t.Fatalf("expected user cfg target, got %s", cfg.TargetDir)
	}
	if cfg.BackupDir != "/user-backup" {
		t.Fatalf("expected user cfg backup, got %s", cfg.BackupDir)
	}
	if strings.Join(cfg.Ignore, ",") != ".git,*.tmp" {
		t.Fatalf("expected configured ignore patterns, got %v", cfg.Ignore)
	}

	// Layer 3: Project config (./.teto.toml) overrides user config
	projCfgPath := filepath.Join(workDir, ".teto.toml")
	writeFile(t, projCfgPath, `
source_dir = "/project-source"
backup_dir = "/project-backup"
`)
	cfg, err = Load(Options{WorkDir: workDir, Getenv: makeEnv(nil)})
	if err != nil {
		t.Fatalf("layer 3 load error: %v", err)
	}
	if cfg.SourceDir != "/project-source" {
		t.Fatalf("expected project source, got %s", cfg.SourceDir)
	}
	if cfg.TargetDir != "/user-target" {
		t.Fatalf("expected inherited user target, got %s", cfg.TargetDir)
	}
	if cfg.BackupDir != "/project-backup" {
		t.Fatalf("expected project backup, got %s", cfg.BackupDir)
	}

	// Layer 2: Env vars override project config
	envMap := map[string]string{
		"TETO_SOURCE_DIR": "/env-source",
		"NO_COLOR":        "1",
	}
	cfg, err = Load(Options{WorkDir: workDir, Getenv: makeEnv(envMap)})
	if err != nil {
		t.Fatalf("layer 2 load error: %v", err)
	}
	if cfg.SourceDir != "/env-source" {
		t.Fatalf("expected env source, got %s", cfg.SourceDir)
	}
	if !cfg.NoColor {
		t.Fatalf("expected NoColor=true from NO_COLOR")
	}

	// Layer 1: CLI flags override env vars
	noColorFlag := true
	cfg, err = Load(Options{
		WorkDir: workDir,
		Getenv:  makeEnv(envMap),
		Overrides: Overrides{
			SourceDir: "/flag-source",
			BackupDir: "/flag-backup",
			NoColor:   &noColorFlag,
		},
	})
	if err != nil {
		t.Fatalf("layer 1 load error: %v", err)
	}
	if cfg.SourceDir != "/flag-source" {
		t.Fatalf("expected flag source, got %s", cfg.SourceDir)
	}
	if cfg.BackupDir != "/flag-backup" {
		t.Fatalf("expected flag backup, got %s", cfg.BackupDir)
	}
}

func TestUnknownTOMLKeyWarningAndParseError(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config.toml")
	writeFile(t, cfgPath, `
source_dir = "/ok"
typo_key = true
another_unknown = "abc"
`)
	cfg, err := Load(Options{
		WorkDir: root,
		Getenv:  func(k string) string { return "" },
		Overrides: Overrides{
			Config: cfgPath,
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Warnings) != 2 {
		t.Fatalf("expected 2 unknown-key warnings, got %d: %v", len(cfg.Warnings), cfg.Warnings)
	}
	joined := strings.Join(cfg.Warnings, "\n")
	if !strings.Contains(joined, "typo_key") || !strings.Contains(joined, "another_unknown") {
		t.Fatalf("warnings missing unknown key names: %s", joined)
	}

	// Parse error reports line and column and returns CodeRuntime.
	badPath := filepath.Join(root, "bad.toml")
	writeFile(t, badPath, "source_dir = [unterminated\n")
	_, err = Load(Options{
		WorkDir: root,
		Getenv:  func(k string) string { return "" },
		Overrides: Overrides{
			Config: badPath,
		},
	})
	if err == nil {
		t.Fatal("expected parse error, got nil")
	}
	if code := exiterr.ExitCode(err); code != exiterr.CodeRuntime {
		t.Fatalf("expected exit code %d, got %d", exiterr.CodeRuntime, code)
	}
	if !strings.Contains(err.Error(), "line ") || !strings.Contains(err.Error(), "col ") {
		t.Fatalf("expected line/col in parse error, got: %s", err.Error())
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
