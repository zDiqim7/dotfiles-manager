# teto

A small, predictable symlink-based dotfiles manager for Linux and macOS (Windows via WSL).

## Supported Platforms & Non-Goals

- **Supported:** Linux and macOS (`amd64`, `arm64`). Windows works inside WSL.
- **Not included (by design):** templating, secret encryption, a state database/cache, or native Windows symlinks.

## Install

### Option 1: Installer script

Inspect first:

```sh
curl -fsSL https://raw.githubusercontent.com/zDiqim7/dotfiles-manager/main/scripts/install.sh -o install.sh
less install.sh
sh install.sh
```

Or run directly:

```sh
curl -fsSL https://raw.githubusercontent.com/zDiqim7/dotfiles-manager/main/scripts/install.sh | sh
```

Optional overrides:

```sh
TETO_VERSION=v0.3.0 INSTALL_DIR="$HOME/.local/bin" sh install.sh
```

The script verifies the archive SHA-256 against `checksums.txt` before installing `teto` with mode `0755`.

### Option 2: Manual download

Download the matching archive and `checksums.txt` from [GitHub Releases](https://github.com/zDiqim7/dotfiles-manager/releases):

```sh
curl -fsSLO "https://github.com/zDiqim7/dotfiles-manager/releases/download/v0.3.0/teto_0.3.0_linux_amd64.tar.gz"
curl -fsSLO "https://github.com/zDiqim7/dotfiles-manager/releases/download/v0.3.0/checksums.txt"
sha256sum -c checksums.txt --ignore-missing   # macOS: shasum -a 256 -c checksums.txt --ignore-missing
tar -xzf teto_0.3.0_linux_amd64.tar.gz
install -m 0755 teto "$HOME/.local/bin/teto"
```

### Option 3: Build from source

Requires Go `1.27.5+` (matching `go.mod`):

```sh
git clone https://github.com/zDiqim7/dotfiles-manager.git
cd dotfiles-manager
go install .
```

## Setup

Initialize XDG directories and a starter config:

```sh
teto init
```

### XDG Paths

| Purpose | Env variable | Default |
| --- | --- | --- |
| Config | `$XDG_CONFIG_HOME/teto/config.toml` | `~/.config/teto/config.toml` |
| Dotfiles repo | `$XDG_DATA_HOME/teto` (managed files under `files/`) | `~/.local/share/teto` |
| Backups | `$XDG_STATE_HOME/teto/backups` | `~/.local/state/teto/backups` |
| Target | `$HOME` | `~` |

### Config Precedence (highest to lowest)

1. CLI flags (`--config`, `--source`, `--backup-dir`, `--no-color`)
2. Environment variables (`TETO_SOURCE_DIR`, `TETO_TARGET_DIR`, `TETO_BACKUP_DIR`, `TETO_CONFIG`, `TETO_NO_COLOR`, `NO_COLOR`)
3. Project config (`./.teto.toml`)
4. User config (`$XDG_CONFIG_HOME/teto/config.toml`)
5. Built-in XDG defaults

Example `config.toml`:

```toml
# Directory containing your dotfiles repository (managed files live in <source_dir>/files).
source_dir = "~/.local/share/teto"

# Destination directory where symlinks are created.
target_dir = "~"

# Directory where replaced files are backed up when running `teto apply --force`.
backup_dir = "~/.local/state/teto/backups"

# Glob/name patterns skipped when scanning the repo.
ignore = [".git", ".DS_Store", "*.bak"]

# Disable ANSI colors by default.
no_color = false
```

Unknown TOML keys emit a warning on `stderr`.

### Shell Completions

Create the completion directory first if it does not exist, then generate the script and restart your shell:

**Fish:**

```fish
mkdir -p ~/.config/fish/completions
teto completion fish > ~/.config/fish/completions/teto.fish
```

**Bash:**

```bash
mkdir -p ~/.local/share/bash-completion/completions
teto completion bash > ~/.local/share/bash-completion/completions/teto
```

**Zsh:**

```zsh
mkdir -p ~/.zsh/completions
teto completion zsh > ~/.zsh/completions/_teto
```

If `~/.zsh/completions` is not yet in your `fpath`, add this to `~/.zshrc`:

```zsh
fpath=(~/.zsh/completions $fpath)
autoload -U compinit && compinit
```

## Quickstart

```sh
# 1. Create XDG config and dotfiles directory
teto init

# 2. Move a file into the repo and symlink it back
teto add ~/.config/micro/settings.json

# 3. Preview pending symlink changes (read-only)
teto plan

# 4. Apply links (add --force to back up and replace conflicting files)
teto apply

# 5. Remove broken symlinks pointing inside the managed repo
teto clean

# 6. Convert a managed symlink back to a regular file (keeps the repo copy)
teto restore ~/.config/micro/settings.json
```

### Scripting & Output Formats

```sh
# Tab-separated plain text (stable, no ANSI color)
teto plan --plain

# Machine-readable JSON (schema_version: 1)
teto plan --json | jq '.actions[] | {action, target}'

# Keep human symbols without ANSI color
NO_COLOR=1 teto plan
```

### Flags

| Flag | Description |
| --- | --- |
| `-f, --force` | Replace existing files (backed up on `apply`; skips prompt on `clean`) |
| `-n, --dry-run` | Preview actions without modifying disk |
| `-y, --yes` | Auto-confirm destructive prompts |
| `-q, --quiet` | Print errors only (mutually exclusive with `--verbose`) |
| `-v, --verbose` | Print extra detail to stderr |
| `-d, --debug` | Show diagnostic details on stderr |
| `--json` | Machine-readable JSON output to stdout (mutually exclusive with `--plain`) |
| `--plain` | Tab-separated plain text output to stdout |
| `--no-input` | Never block waiting for stdin |
| `--no-color` | Disable ANSI colors |
| `--config <file>` | Override config file path |
| `--version` | Print version and exit |
| `-h, --help` | Show help |

Command-specific flags: `--source` (`plan`, `apply`, `add`, `clean`, `restore`), `--backup-dir` (`apply`).

### Exit Codes

| Code | Meaning |
| --- | --- |
| `0` | Success, noop, or dry-run |
| `1` | Runtime error, safety refusal, or declined/non-interactive confirmation |
| `2` | Usage error (unknown command/flag, bad args, mutually exclusive flags) |
| `3` | Conflicts remain (`teto plan` / `teto apply`) |

## Safety

- **Backups on `--force`:** `teto apply --force` backs up regular files and external symlinks into `backup_dir` before replacing them.
- **Directory protection:** `teto apply --force`, `teto add`, and `teto restore` refuse to overwrite or move directories.
- **Boundary checks:** containment checks validate resolved parent directories with `IsInsideDir` and never follow the leaf symlink, preventing prefix-trap escapes (e.g., `teto` vs `teto-old`).
- **TOCTOU guards:** `clean` and `restore` re-verify `lstat` and symlink target immediately before removing or replacing a file.
- **Safe restore:** `teto restore` writes to a temp file, syncs, and atomically renames over the managed symlink while leaving the repository copy intact. It refuses externally overwritten regular files.
- **Cross-device moves:** `teto add` falls back to copy-and-remove on `EXDEV` and rolls back if symlink creation fails.

## Uninstall

Remove the binary:

```sh
rm -f "$HOME/.local/bin/teto"
```

Optionally remove config, dotfiles repo, and backups:

```sh
# Make sure any managed files are restored first (e.g. `teto restore <path>`)
rm -rf "${XDG_CONFIG_HOME:-$HOME/.config}/teto"
rm -rf "${XDG_DATA_HOME:-$HOME/.local/share}/teto"
rm -rf "${XDG_STATE_HOME:-$HOME/.local/state}/teto"
```
