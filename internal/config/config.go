package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"teto/internal/exiterr"
)

// Config holds the resolved runtime configuration for teto.
type Config struct {
	SourceDir   string
	TargetDir   string
	BackupDir   string
	Ignore      []string
	ConfigFile  string
	NoColor     bool
	LoadedFiles []string
	Warnings    []string
}

// Overrides carries explicit CLI flag values (highest precedence layer).
type Overrides struct {
	SourceDir string
	TargetDir string
	BackupDir string
	Config    string
	NoColor   *bool
}

// Options controls where Load reads environment variables and relative paths from.
type Options struct {
	WorkDir   string
	Getenv    func(string) string
	Overrides Overrides
}

type fileConfig struct {
	SourceDir string   `toml:"source_dir"`
	TargetDir string   `toml:"target_dir"`
	BackupDir string   `toml:"backup_dir"`
	Ignore    []string `toml:"ignore"`
	NoColor   *bool    `toml:"no_color"`
}

// DefaultOptions uses the current process environment and working directory.
func DefaultOptions(overrides Overrides) Options {
	wd, _ := os.Getwd()
	return Options{
		WorkDir:   wd,
		Getenv:    os.Getenv,
		Overrides: overrides,
	}
}

// Load resolves configuration with 5-layer precedence (highest to lowest):
//  1. CLI flags (Overrides)
//  2. Environment variables (TETO_SOURCE_DIR, TETO_TARGET_DIR, TETO_BACKUP_DIR, TETO_CONFIG, TETO_NO_COLOR, NO_COLOR)
//  3. Project config (./.teto.toml)
//  4. User config ($XDG_CONFIG_HOME/teto/config.toml, fallback ~/.config/teto/config.toml)
//  5. XDG defaults (repo $XDG_DATA_HOME/teto, backups $XDG_STATE_HOME/teto/backups, target $HOME)
func Load(opts Options) (*Config, error) {
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	workDir := opts.WorkDir
	if workDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, exiterr.Runtime("failed to determine working directory", "check directory permissions", err)
		}
		workDir = wd
	}

	home := getenv("HOME")
	xdgConfig := envOrFallback(getenv, "XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	xdgData := envOrFallback(getenv, "XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	xdgState := envOrFallback(getenv, "XDG_STATE_HOME", filepath.Join(home, ".local", "state"))

	// Layer 5: XDG defaults
	cfg := &Config{
		SourceDir: filepath.Join(xdgData, "teto"),
		TargetDir: home,
		BackupDir: filepath.Join(xdgState, "teto", "backups"),
		Ignore:    []string{".git", ".DS_Store", "*.bak"},
	}

	// Determine explicit config path from env (layer 2) or flag (layer 1)
	explicitConfig := getenv("TETO_CONFIG")
	if opts.Overrides.Config != "" {
		explicitConfig = opts.Overrides.Config
	}

	if explicitConfig != "" {
		resolved := expandHome(explicitConfig, home)
		if err := applyTOMLFile(cfg, resolved, home, true); err != nil {
			return nil, err
		}
		cfg.ConfigFile = resolved
	} else {
		// Layer 4: User config ($XDG_CONFIG_HOME/teto/config.toml)
		userCfg := filepath.Join(xdgConfig, "teto", "config.toml")
		if err := applyTOMLFile(cfg, userCfg, home, false); err != nil {
			return nil, err
		}
		// Layer 3: Project config (./.teto.toml)
		projCfg := filepath.Join(workDir, ".teto.toml")
		if err := applyTOMLFile(cfg, projCfg, home, false); err != nil {
			return nil, err
		}
	}

	// Layer 2: Environment variables
	if v := getenv("TETO_SOURCE_DIR"); v != "" {
		cfg.SourceDir = expandHome(v, home)
	}
	if v := getenv("TETO_TARGET_DIR"); v != "" {
		cfg.TargetDir = expandHome(v, home)
	}
	if v := getenv("TETO_BACKUP_DIR"); v != "" {
		cfg.BackupDir = expandHome(v, home)
	}
	if getenv("NO_COLOR") != "" || getenv("TETO_NO_COLOR") != "" {
		cfg.NoColor = true
	}

	// Layer 1: CLI flags
	if opts.Overrides.SourceDir != "" {
		cfg.SourceDir = expandHome(opts.Overrides.SourceDir, home)
	}
	if opts.Overrides.TargetDir != "" {
		cfg.TargetDir = expandHome(opts.Overrides.TargetDir, home)
	}
	if opts.Overrides.BackupDir != "" {
		cfg.BackupDir = expandHome(opts.Overrides.BackupDir, home)
	}
	if opts.Overrides.NoColor != nil && *opts.Overrides.NoColor {
		cfg.NoColor = true
	}

	return cfg, nil
}

func applyTOMLFile(cfg *Config, path string, home string, required bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !required {
			return nil
		}
		if required {
			return exiterr.Runtime(
				fmt.Sprintf("cannot read config file %q", path),
				"verify the path passed to --config or TETO_CONFIG exists and is readable",
				err,
			)
		}
		return exiterr.Runtime(
			fmt.Sprintf("cannot read config file %q", path),
			"check file permissions",
			err,
		)
	}

	var fc fileConfig
	md, err := toml.Decode(string(data), &fc)
	if err != nil {
		var pe toml.ParseError
		if errors.As(err, &pe) {
			return exiterr.Runtime(
				fmt.Sprintf("invalid TOML in %s (line %d, col %d): %s", path, pe.Position.Line, pe.Position.Col, pe.Message),
				"fix the TOML syntax at the indicated line and column",
				err,
			)
		}
		return exiterr.Runtime(
			fmt.Sprintf("failed to parse config file %s", path),
			"check the TOML syntax in your config file",
			err,
		)
	}

	for _, key := range md.Undecoded() {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("warning: unknown config key %q in %s", key.String(), path))
	}

	if fc.SourceDir != "" {
		cfg.SourceDir = expandHome(fc.SourceDir, home)
	}
	if fc.TargetDir != "" {
		cfg.TargetDir = expandHome(fc.TargetDir, home)
	}
	if fc.BackupDir != "" {
		cfg.BackupDir = expandHome(fc.BackupDir, home)
	}
	if fc.Ignore != nil {
		cfg.Ignore = append([]string(nil), fc.Ignore...)
	}
	if fc.NoColor != nil {
		cfg.NoColor = *fc.NoColor
	}

	cfg.LoadedFiles = append(cfg.LoadedFiles, path)
	if cfg.ConfigFile == "" {
		cfg.ConfigFile = path
	}
	return nil
}

func envOrFallback(getenv func(string) string, key, fallback string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return fallback
}

func expandHome(p, home string) string {
	if home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}
