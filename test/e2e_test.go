package test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func buildBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "teto")
	cmd := exec.Command("go", "build", "-o", bin, "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}
	return bin
}

func isolatedEnv(t *testing.T) []string {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	source := filepath.Join(root, "xdg-data", "teto", "files")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(root, "xdg-config"),
		"XDG_DATA_HOME=" + filepath.Join(root, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(root, "xdg-state"),
	}
}

func runTeto(t *testing.T, bin string, env []string, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("failed to run %v: %v", args, err)
		}
	}
	return code, stdout.String(), stderr.String()
}

func TestE2ESlice0And1(t *testing.T) {
	bin := buildBinary(t)
	env := isolatedEnv(t)

	t.Run("help shows Examples before commands and complete aligned flags", func(t *testing.T) {
		helpEnv := append(append([]string(nil), env...), "NO_COLOR=1")
		code, stdout, stderr := runTeto(t, bin, helpEnv, "--help")
		if code != 0 {
			t.Fatalf("exit %d, stderr: %s", code, stderr)
		}
		exIdx := strings.Index(stdout, "Examples:")
		commandsIdx := strings.Index(stdout, "Commands:")
		flagsIdx := strings.Index(stdout, "Flags:")
		if exIdx == -1 || commandsIdx == -1 || flagsIdx == -1 {
			t.Fatalf("expected Examples, Commands, and Flags in --help output:\n%s", stdout)
		}
		if exIdx >= commandsIdx || commandsIdx >= flagsIdx {
			t.Fatalf("expected Examples before Commands before Flags:\n%s", stdout)
		}
		if !strings.Contains(stdout, "Usage:\n  teto <command> [flags]\n\nExamples:") {
			t.Fatalf("expected blank line between Usage and Examples:\n%s", stdout)
		}
		if !strings.Contains(stdout, "\n  -f, --force") || !strings.Contains(stdout, "\n      --json") {
			t.Fatalf("expected long-only flags aligned under long flag column:\n%s", stdout)
		}
		if !strings.Contains(stdout, "A small, predictable dotfiles manager.") {
			t.Fatalf("unexpected help tagline:\n%s", stdout)
		}
		for _, flag := range []string{
			"-f, --force", "-n, --dry-run", "-y, --yes", "-q, --quiet", "-v, --verbose",
			"-d, --debug", "--json", "--plain", "--no-input", "--version", "-h, --help",
			"--no-color", "--config",
		} {
			if !strings.Contains(stdout, flag) {
				t.Errorf("help missing %q:\n%s", flag, stdout)
			}
		}
		if strings.Contains(stdout, "\x1b[") {
			t.Fatalf("NO_COLOR=1 help contains ANSI escapes: %q", stdout)
		}
	})

	t.Run("version flag prints version while -v means verbose", func(t *testing.T) {
		code, stdout, stderr := runTeto(t, bin, env, "--version")
		if code != 0 {
			t.Fatalf("--version exit %d, stderr: %s", code, stderr)
		}
		if !strings.Contains(stdout, "teto vdev") {
			t.Fatalf("unexpected --version output: %q", stdout)
		}

		code, stdout, stderr = runTeto(t, bin, env, "-v", "plan")
		if code != 0 {
			t.Fatalf("-v plan exit %d, stderr: %s", code, stderr)
		}
		if strings.Contains(stdout, "teto vdev") {
			t.Fatalf("-v should mean verbose, not version; stdout=%q", stdout)
		}
	})

	t.Run("typo suggests plan and exits 2", func(t *testing.T) {
		code, _, stderr := runTeto(t, bin, env, "paln")
		if code != 2 {
			t.Fatalf("expected exit 2, got %d (stderr=%q)", code, stderr)
		}
		if !strings.Contains(stderr, "plan") {
			t.Fatalf("expected suggestion 'plan' in stderr, got %q", stderr)
		}
	})

	t.Run("completion fish writes script to stdout", func(t *testing.T) {
		code, stdout, stderr := runTeto(t, bin, env, "completion", "fish")
		if code != 0 {
			t.Fatalf("exit %d, stderr: %s", code, stderr)
		}
		if !strings.Contains(stdout, "complete -c teto") && !strings.Contains(stdout, "__teto") {
			t.Fatalf("expected fish completion script on stdout, got:\n%s", stdout)
		}
	})

	t.Run("mutually exclusive flags exit 2", func(t *testing.T) {
		code, _, _ := runTeto(t, bin, env, "-q", "-v", "plan")
		if code != 2 {
			t.Fatalf("expected exit 2 for -q -v, got %d", code)
		}
		code, _, _ = runTeto(t, bin, env, "--json", "--plain", "plan")
		if code != 2 {
			t.Fatalf("expected exit 2 for --json --plain, got %d", code)
		}
	})

	t.Run("add and restore enforce ExactArgs(1)", func(t *testing.T) {
		for _, sub := range []string{"add", "restore"} {
			code, _, _ := runTeto(t, bin, env, sub)
			if code != 2 {
				t.Fatalf("%s with 0 args: expected exit 2, got %d", sub, code)
			}
		}
		var home string
		for _, item := range env {
			if strings.HasPrefix(item, "HOME=") {
				home = strings.TrimPrefix(item, "HOME=")
			}
		}
		if err := os.MkdirAll(home, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("bash"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, sub := range []string{"add", "restore"} {
			code, _, stderr := runTeto(t, bin, env, sub, "~/.bashrc")
			if code != 0 {
				t.Fatalf("%s with 1 arg: expected exit 0, got %d (stderr=%q)", sub, code, stderr)
			}
		}
	})

	t.Run("unknown TOML key warns on stderr", func(t *testing.T) {
		env, _, _, _ := planningEnv(t)
		cfgFile := filepath.Join(t.TempDir(), "teto.toml")
		if err := os.WriteFile(cfgFile, []byte("bogus_option = 42\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		code, _, stderr := runTeto(t, bin, env, "--config", cfgFile, "plan")
		if code != 0 {
			t.Fatalf("exit %d, stderr: %s", code, stderr)
		}
		if !strings.Contains(stderr, "bogus_option") {
			t.Fatalf("expected unknown key warning on stderr, got %q", stderr)
		}
	})
}

func TestE2ESlice4Add(t *testing.T) {
	bin := buildBinary(t)

	t.Run("dry-run leaves target and source unchanged", func(t *testing.T) {
		env, home, source, _ := planningEnv(t)
		target := filepath.Join(home, ".config", "nano", "nanorc")
		writeFixture(t, targetDirFixtureRoot(home), ".config/nano/nanorc", "nano")
		_ = source
		code, stdout, _ := runTeto(t, bin, env, "add", "--dry-run", "~/.config/nano/nanorc")
		if code != 0 {
			t.Fatalf("dry-run add exit=%d stdout=%q", code, stdout)
		}
		if !strings.Contains(stdout, "+ add") {
			t.Errorf("dry-run output missing add action:\n%s", stdout)
		}
		if info, err := os.Lstat(target); err != nil || info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("dry-run changed target: %v", err)
		}
	})

	t.Run("add moves, rerun links, and plan is noop", func(t *testing.T) {
		env, home, source, _ := planningEnv(t)
		target := filepath.Join(home, ".config", "nano", "nanorc")
		writeFixture(t, home, ".config/nano/nanorc", "nano")
		if err := os.Chmod(target, 0o640); err != nil {
			t.Fatal(err)
		}
		code, stdout, _ := runTeto(t, bin, env, "add", "~/.config/nano/nanorc")
		if code != 0 {
			t.Fatalf("add exit=%d stdout=%q", code, stdout)
		}
		if !strings.Contains(stdout, "✓ added") {
			t.Errorf("add output missing added:\n%s", stdout)
		}
		dst := filepath.Join(source, ".config", "nano", "nanorc")
		data, err := os.ReadFile(dst)
		if err != nil || string(data) != "nano" {
			t.Fatalf("moved content = %q, %v", data, err)
		}
		info, err := os.Stat(dst)
		if err != nil || info.Mode().Perm() != 0o640 {
			t.Fatalf("moved mode = %v, %v", info.Mode().Perm(), err)
		}
		link, err := os.Readlink(target)
		if err != nil || link != dst {
			t.Fatalf("target link = %q, %v", link, err)
		}
		code, stdout, _ = runTeto(t, bin, env, "add", "~/.config/nano/nanorc")
		if code != 0 || !strings.Contains(stdout, "= linked") {
			t.Fatalf("idempotent add code=%d stdout=%q", code, stdout)
		}
		code, stdout, _ = runTeto(t, bin, env, "plan")
		if code != 0 || !strings.Contains(stdout, "✓ Nothing to do") {
			t.Fatalf("post-add plan code=%d stdout=%q", code, stdout)
		}
	})

	t.Run("add JSON has valid schema", func(t *testing.T) {
		env, home, _, _ := planningEnv(t)
		writeFixture(t, home, ".bashrc", "bash")
		code, stdout, stderr := runTeto(t, bin, env, "add", "--json", "~/.bashrc")
		if code != 0 {
			t.Fatalf("add --json exit=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		if stderr != "" || strings.Contains(stdout, "\x1b[") {
			t.Fatalf("unexpected JSON stderr/ANSI: stderr=%q stdout=%q", stderr, stdout)
		}
		var payload struct {
			SchemaVersion int            `json:"schema_version"`
			Summary       map[string]int `json:"summary"`
			Actions       []struct {
				Action string `json:"action"`
				Source string `json:"source"`
				Target string `json:"target"`
			} `json:"actions"`
		}
		if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
			t.Fatalf("invalid add JSON: %v\n%s", err, stdout)
		}
		if payload.SchemaVersion != 1 || len(payload.Actions) != 1 {
			t.Fatalf("unexpected add JSON: %+v", payload)
		}
	})

	t.Run("refusals preserve target and destination", func(t *testing.T) {
		env, home, source, _ := planningEnv(t)
		outside := filepath.Join(filepath.Dir(home), "outside")
		writeFixture(t, filepath.Dir(home), "outside", "outside")
		code, _, _ := runTeto(t, bin, env, "add", outside)
		if code != 1 {
			t.Fatalf("outside add exit=%d", code)
		}
		if err := os.MkdirAll(filepath.Join(home, "directory"), 0o755); err != nil {
			t.Fatal(err)
		}
		code, _, _ = runTeto(t, bin, env, "add", "~/directory")
		if code != 1 {
			t.Fatalf("directory add exit=%d", code)
		}
		externalTarget := filepath.Join(home, "external")
		if err := os.Symlink(outside, externalTarget); err != nil {
			t.Fatal(err)
		}
		code, _, _ = runTeto(t, bin, env, "add", "~/external")
		if code != 1 {
			t.Fatalf("external symlink add exit=%d", code)
		}

		target := filepath.Join(home, "conflict")
		dst := filepath.Join(source, "conflict")
		writeFixture(t, home, "conflict", "target")
		writeFixture(t, source, "conflict", "destination")
		code, _, _ = runTeto(t, bin, env, "add", "~/conflict")
		if code != 3 {
			t.Fatalf("destination conflict exit=%d", code)
		}
		targetData, _ := os.ReadFile(target)
		dstData, _ := os.ReadFile(dst)
		if string(targetData) != "target" || string(dstData) != "destination" {
			t.Fatal("destination conflict modified files")
		}
	})

	t.Run("apply conflict stderr has only warning", func(t *testing.T) {
		env, home, source, _ := planningEnv(t)
		writeFixture(t, source, ".gitconfig", "source")
		writeFixture(t, home, ".gitconfig", "target")
		code, _, stderr := runTeto(t, bin, env, "apply", "--no-input")
		if code != 3 {
			t.Fatalf("apply conflict exit=%d", code)
		}
		if !strings.Contains(stderr, "warn  nothing overwritten.") {
			t.Fatalf("missing warning: %q", stderr)
		}
		if strings.Contains(stderr, "error: plan contains conflicts") || strings.Contains(stderr, "Hint: resolve conflicts") {
			t.Fatalf("duplicate apply conflict error present: %q", stderr)
		}
	})
}

func TestE2ESlice5CleanAndRestore(t *testing.T) {
	bin := buildBinary(t)

	setupBrokenManaged := func(t *testing.T, env []string) (string, string, string) {
		t.Helper()
		var home, source string
		for _, item := range env {
			if strings.HasPrefix(item, "HOME=") {
				home = strings.TrimPrefix(item, "HOME=")
			}
			if strings.HasPrefix(item, "XDG_DATA_HOME=") {
				source = filepath.Join(strings.TrimPrefix(item, "XDG_DATA_HOME="), "teto", "files")
			}
		}
		target := filepath.Join(home, ".config", "micro", "settings.json")
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(source, ".config", "micro", "settings.json"), target); err != nil {
			t.Fatal(err)
		}
		return home, source, target
	}

	setupManagedRestore := func(t *testing.T, env []string, content string, mode os.FileMode) (string, string, string) {
		t.Helper()
		var home, source string
		for _, item := range env {
			if strings.HasPrefix(item, "HOME=") {
				home = strings.TrimPrefix(item, "HOME=")
			}
			if strings.HasPrefix(item, "XDG_DATA_HOME=") {
				source = filepath.Join(strings.TrimPrefix(item, "XDG_DATA_HOME="), "teto", "files")
			}
		}
		rel := filepath.Join(".config", "micro", "settings.json")
		sourceFile := filepath.Join(source, rel)
		target := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(sourceFile), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sourceFile, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(sourceFile, target); err != nil {
			t.Fatal(err)
		}
		return home, source, target
	}

	t.Run("clean confirmation dry-run and yes lifecycle", func(t *testing.T) {
		env, _, _, _ := planningEnv(t)
		home, source, managed := setupBrokenManaged(t, env)
		_ = home
		_ = source
		external := filepath.Join(filepath.Dir(home), ".oldrc")
		if err := os.Symlink(filepath.Join(filepath.Dir(filepath.Dir(source)), "teto-old", "files", ".oldrc"), external); err != nil {
			t.Fatal(err)
		}

		code, _, stderr := runTeto(t, bin, env, "clean", "--no-input")
		if code != 1 {
			t.Fatalf("clean --no-input exit=%d stderr=%q", code, stderr)
		}
		if !strings.Contains(stderr, "error: confirmation required to remove broken managed symlinks") {
			t.Fatalf("unexpected clean --no-input stderr error: %q", stderr)
		}
		if strings.Count(stderr, "Rerun with --yes to remove them") != 1 {
			t.Fatalf("expected single --yes hint in stderr, got: %q", stderr)
		}
		if _, err := os.Lstat(managed); err != nil {
			t.Fatalf("clean --no-input removed symlink: %v", err)
		}

		code, stdout, stderr := runTeto(t, bin, env, "clean", "--dry-run")
		if code != 0 {
			t.Fatalf("clean --dry-run exit=%d stderr=%q", code, stderr)
		}
		for _, want := range []string{"- clean", ".config/micro/settings.json", "broken managed symlink"} {
			if !strings.Contains(stdout, want) {
				t.Fatalf("clean --dry-run missing %q:\n%s", want, stdout)
			}
		}
		if _, err := os.Lstat(managed); err != nil {
			t.Fatalf("clean --dry-run removed symlink: %v", err)
		}

		code, stdout, stderr = runTeto(t, bin, env, "clean", "--yes")
		if code != 0 {
			t.Fatalf("clean --yes exit=%d stderr=%q", code, stderr)
		}
		if !strings.Contains(stdout, "- removed") || !strings.Contains(stdout, ".config/micro/settings.json") {
			t.Fatalf("clean --yes output:\n%s", stdout)
		}
		if _, err := os.Lstat(managed); !os.IsNotExist(err) {
			t.Fatalf("managed broken symlink remains: %v", err)
		}
		if _, err := os.Lstat(external); err != nil {
			t.Fatalf("clean --yes touched teto-old broken symlink: %v", err)
		}

		code, stdout, stderr = runTeto(t, bin, env, "clean", "--no-input")
		if code != 0 {
			t.Fatalf("clean rerun exit=%d stderr=%q", code, stderr)
		}
		if !strings.Contains(stdout, "✓ Nothing to clean. No broken managed symlinks.") {
			t.Fatalf("clean rerun output:\n%s", stdout)
		}
		if _, err := os.Lstat(external); err != nil {
			t.Fatalf("clean rerun touched external broken symlink: %v", err)
		}
	})

	t.Run("clean JSON is valid with empty stderr", func(t *testing.T) {
		env, _, _, _ := planningEnv(t)
		_, _, managed := setupBrokenManaged(t, env)
		code, stdout, stderr := runTeto(t, bin, env, "clean", "--json", "--yes")
		if code != 0 {
			t.Fatalf("clean --json exit=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		if stderr != "" {
			t.Fatalf("clean --json stderr = %q", stderr)
		}
		var payload struct {
			SchemaVersion int            `json:"schema_version"`
			Summary       map[string]int `json:"summary"`
			Actions       []struct {
				Action string `json:"action"`
				Source string `json:"source"`
				Target string `json:"target"`
				State  string `json:"state"`
			} `json:"actions"`
		}
		if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
			t.Fatalf("invalid clean JSON: %v\n%s", err, stdout)
		}
		if payload.SchemaVersion != 1 || len(payload.Actions) != 1 ||
			payload.Actions[0].Action != "removed" ||
			payload.Actions[0].Target != "~/.config/micro/settings.json" ||
			payload.Actions[0].State != "broken_managed_symlink" {
			t.Fatalf("unexpected clean JSON: %+v", payload)
		}
		if _, err := os.Lstat(managed); !os.IsNotExist(err) {
			t.Fatalf("clean --json did not remove managed symlink: %v", err)
		}
	})

	t.Run("restore dry-run, replace, source intact, and plan conflict", func(t *testing.T) {
		env, _, _, _ := planningEnv(t)
		content := "{\n  \"theme\": \"catppuccin\"\n}\n"
		home, source, target := setupManagedRestore(t, env, content, 0o640)
		_ = home
		sourceFile := filepath.Join(source, ".config", "micro", "settings.json")

		code, stdout, stderr := runTeto(t, bin, env, "restore", "--dry-run", "~/.config/micro/settings.json")
		if code != 0 {
			t.Fatalf("restore --dry-run exit=%d stderr=%q", code, stderr)
		}
		for _, want := range []string{"+ restore", ".config/micro/settings.json", "would copy from files/.config/micro/settings.json", "teto plan"} {
			if !strings.Contains(stdout, want) {
				t.Fatalf("restore --dry-run missing %q:\n%s", want, stdout)
			}
		}
		if info, err := os.Lstat(target); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("restore --dry-run changed target: %v, %v", info, err)
		}

		code, stdout, stderr = runTeto(t, bin, env, "restore", "~/.config/micro/settings.json")
		if code != 0 {
			t.Fatalf("restore exit=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		for _, want := range []string{"✓ restored", ".config/micro/settings.json", "copied from files/.config/micro/settings.json"} {
			if !strings.Contains(stdout, want) {
				t.Fatalf("restore missing %q:\n%s", want, stdout)
			}
		}
		info, err := os.Lstat(target)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm() != 0o640 {
			t.Fatalf("restored target mode = %v", info.Mode())
		}
		data, err := os.ReadFile(target)
		if err != nil || string(data) != content {
			t.Fatalf("restored content = %q, %v", data, err)
		}
		sourceData, err := os.ReadFile(sourceFile)
		if err != nil || string(sourceData) != content {
			t.Fatalf("repo source changed: %q, %v", sourceData, err)
		}
		sourceInfo, err := os.Stat(sourceFile)
		if err != nil || sourceInfo.Mode().Perm() != 0o640 {
			t.Fatalf("repo source mode = %v, %v", sourceInfo.Mode().Perm(), err)
		}

		code, stdout, stderr = runTeto(t, bin, env, "plan")
		if code != 3 {
			t.Fatalf("plan after restore exit=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		if !strings.Contains(stdout, "! conflict") || !strings.Contains(stdout, ".config/micro/settings.json") {
			t.Fatalf("plan after restore missing conflict:\n%s", stdout)
		}
	})

	t.Run("restore refuses external overwrite and preserves file", func(t *testing.T) {
		env, _, _, _ := planningEnv(t)
		_, source, target := setupManagedRestore(t, env, "repo content", 0o640)
		sourceFile := filepath.Join(source, ".config", "micro", "settings.json")
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("edited by another app"), 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, stderr := runTeto(t, bin, env, "restore", "~/.config/micro/settings.json")
		if code != 1 {
			t.Fatalf("restore refusal exit=%d stderr=%q", code, stderr)
		}
		if !strings.Contains(stderr, "regular file") {
			t.Fatalf("restore refusal stderr missing reason: %q", stderr)
		}
		if !strings.Contains(stderr, "Hint: Inspect the file or run teto plan to compare it against the repo copy.") {
			t.Fatalf("restore refusal stderr missing actionable hint: %q", stderr)
		}
		info, err := os.Lstat(target)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != 0o600 {
			t.Fatalf("external overwrite changed mode: %v, %v", info, err)
		}
		data, err := os.ReadFile(target)
		if err != nil || string(data) != "edited by another app" {
			t.Fatalf("external overwrite changed content: %q, %v", data, err)
		}
		if sourceData, err := os.ReadFile(sourceFile); err != nil || string(sourceData) != "repo content" {
			t.Fatalf("repo source changed: %q, %v", sourceData, err)
		}
	})

	t.Run("restore JSON is valid with empty stderr", func(t *testing.T) {
		env, _, _, _ := planningEnv(t)
		_, _, target := setupManagedRestore(t, env, "repo content", 0o644)
		code, stdout, stderr := runTeto(t, bin, env, "restore", "--json", "~/.config/micro/settings.json")
		if code != 0 {
			t.Fatalf("restore --json exit=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		if stderr != "" {
			t.Fatalf("restore --json stderr = %q", stderr)
		}
		var payload struct {
			SchemaVersion int            `json:"schema_version"`
			Summary       map[string]int `json:"summary"`
			Actions       []struct {
				Action string `json:"action"`
				Source string `json:"source"`
				Target string `json:"target"`
				State  string `json:"state"`
			} `json:"actions"`
		}
		if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
			t.Fatalf("invalid restore JSON: %v\n%s", err, stdout)
		}
		if payload.SchemaVersion != 1 || len(payload.Actions) != 1 ||
			payload.Actions[0].Action != "restored" ||
			payload.Actions[0].Target != "~/.config/micro/settings.json" {
			t.Fatalf("unexpected restore JSON: %+v", payload)
		}
		if info, err := os.Lstat(target); err != nil || info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("restore --json target still symlink: %v, %v", info, err)
		}
	})
}

func targetDirFixtureRoot(home string) string {
	return home
}

func TestE2ESlice2Plan(t *testing.T) {
	bin := buildBinary(t)

	t.Run("renders all states read-only and excludes external broken links", func(t *testing.T) {
		env, home, source, backup := planningEnv(t)
		writeFixture(t, source, ".config/nano/nanorc", "new config")
		writeFixture(t, source, ".bashrc", "bash config")
		writeFixture(t, source, ".gitconfig", "git config")
		writeFixture(t, source, ".git/ignored", "ignored")
		writeFixture(t, source, ".cache/file.bak", "ignored backup")
		writeFixture(t, source, "nested/.DS_Store", "ignored metadata")

		if err := os.MkdirAll(filepath.Join(home, ".config", "nano"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(source, ".bashrc"), filepath.Join(home, ".bashrc")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("existing"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(source, "deleted"), filepath.Join(home, ".oldrc")); err != nil {
			t.Fatal(err)
		}
		sibling := filepath.Join(filepath.Dir(home), "teto-old")
		if err := os.MkdirAll(sibling, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(sibling, "deleted"), filepath.Join(home, ".external-broken")); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(backup, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(source, "deleted-backup"), filepath.Join(backup, "stale")); err != nil {
			t.Fatal(err)
		}

		before := snapshotTree(t, filepath.Dir(home))
		code, stdout, stderr := runTeto(t, bin, env, "plan")
		after := snapshotTree(t, filepath.Dir(home))
		if code != 3 {
			t.Fatalf("plan exit = %d, want 3; stdout=%q stderr=%q", code, stdout, stderr)
		}
		if stderr != "" {
			t.Fatalf("plan conflict repeated errors on stderr: %q", stderr)
		}
		for _, line := range []string{
			"+ create    .config/nano/nanorc",
			"= linked    .bashrc",
			"! conflict  .gitconfig",
			"- clean     .oldrc",
			"Plan  1 create · 1 linked · 1 conflict · 1 clean",
		} {
			if !strings.Contains(stdout, line) {
				t.Errorf("plan output missing %q:\n%s", line, stdout)
			}
		}
		if strings.Contains(stdout, ".external-broken") || strings.Contains(stdout, "backup/stale") {
			t.Errorf("external or backup symlink leaked into plan:\n%s", stdout)
		}
		if !equalSnapshot(before, after) {
			t.Fatal("teto plan modified files or filesystem metadata")
		}
	})

	t.Run("clean state exits zero", func(t *testing.T) {
		env, home, source, _ := planningEnv(t)
		writeFixture(t, source, ".bashrc", "bash config")
		if err := os.Symlink(filepath.Join(source, ".bashrc"), filepath.Join(home, ".bashrc")); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr := runTeto(t, bin, env, "plan")
		if code != 0 || !strings.Contains(stdout, "✓ Nothing to do. Everything is up to date.") {
			t.Fatalf("clean plan code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
	})

	t.Run("NO_COLOR preserves action symbols", func(t *testing.T) {
		env, home, source, _ := planningEnv(t)
		writeFixture(t, source, "create", "new")
		writeFixture(t, source, "conflict", "source")
		if err := os.WriteFile(filepath.Join(home, "conflict"), []byte("target"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(source, "missing"), filepath.Join(home, "clean")); err != nil {
			t.Fatal(err)
		}
		code, stdout, _ := runTeto(t, bin, withEnv(env, "NO_COLOR", "1"), "plan")
		if code != 3 {
			t.Fatalf("plan exit = %d, want 3", code)
		}
		if strings.Contains(stdout, "\x1b[") {
			t.Fatalf("NO_COLOR plan contains ANSI: %q", stdout)
		}
		for _, symbol := range []string{"+ create", "! conflict", "- clean"} {
			if !strings.Contains(stdout, symbol) {
				t.Errorf("plan output missing %q:\n%s", symbol, stdout)
			}
		}
	})

	t.Run("plain output is TSV with home paths", func(t *testing.T) {
		env, home, source, _ := planningEnv(t)
		writeFixture(t, source, ".config/nano/nanorc", "new")
		writeFixture(t, source, ".bashrc", "linked")
		writeFixture(t, source, ".gitconfig", "conflict")
		if err := os.Symlink(filepath.Join(source, ".bashrc"), filepath.Join(home, ".bashrc")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("existing"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(source, "deleted"), filepath.Join(home, ".oldrc")); err != nil {
			t.Fatal(err)
		}
		code, stdout, _ := runTeto(t, bin, env, "plan", "--plain")
		if code != 3 {
			t.Fatalf("plan --plain exit = %d, want 3; stdout=%q", code, stdout)
		}
		for _, line := range []string{
			"CREATE\t~/.config/nano/nanorc",
			"LINKED\t~/.bashrc",
			"CONFLICT\t~/.gitconfig",
			"CLEAN\t~/.oldrc",
		} {
			if !strings.Contains(stdout, line+"\n") {
				t.Errorf("plain output missing %q:\n%s", line, stdout)
			}
		}
		if strings.Contains(stdout, "\x1b[") {
			t.Fatal("plain output contains ANSI")
		}
	})

	t.Run("JSON is valid and keeps diagnostics off stderr", func(t *testing.T) {
		env, home, source, _ := planningEnv(t)
		writeFixture(t, source, ".gitconfig", "source")
		if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("target"), 0o644); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr := runTeto(t, bin, env, "plan", "--json")
		if code != 3 {
			t.Fatalf("plan --json exit = %d, want 3", code)
		}
		if stderr != "" {
			t.Fatalf("plan --json wrote to stderr: %q", stderr)
		}
		if strings.Contains(stdout, "\x1b[") {
			t.Fatal("JSON output contains ANSI")
		}
		var payload struct {
			SchemaVersion int `json:"schema_version"`
			Summary       struct {
				Create   int `json:"create"`
				Linked   int `json:"linked"`
				Conflict int `json:"conflict"`
				Clean    int `json:"clean"`
			} `json:"summary"`
			Actions []struct {
				Action string `json:"action"`
				State  string `json:"state"`
				Source string `json:"source"`
				Target string `json:"target"`
				Reason string `json:"reason"`
			} `json:"actions"`
		}
		if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, stdout)
		}
		if payload.SchemaVersion != 1 || payload.Summary.Conflict != 1 || len(payload.Actions) != 1 {
			t.Fatalf("unexpected JSON payload: %+v", payload)
		}
		action := payload.Actions[0]
		if !strings.HasSuffix(action.Source, "/xdg-data/teto/files/.gitconfig") ||
			action.Target != "~/.gitconfig" ||
			action.Reason != "regular file exists; use --force" {
			t.Errorf("unexpected JSON action: %+v", action)
		}
	})

	t.Run("missing source gives friendly runtime error", func(t *testing.T) {
		env, _, _, _ := planningEnv(t)
		env = withEnv(env, "TETO_SOURCE_DIR", filepath.Join(t.TempDir(), "missing-source"))
		code, _, stderr := runTeto(t, bin, env, "plan")
		if code != 1 || !strings.Contains(stderr, "Run teto init") {
			t.Fatalf("missing source code=%d stderr=%q", code, stderr)
		}
	})
}

func planningEnv(t *testing.T) ([]string, string, string, string) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	source := filepath.Join(root, "xdg-data", "teto", "files")
	backup := filepath.Join(root, "xdg-state", "teto", "backups")
	for _, dir := range []string{home, source, backup, filepath.Join(root, "xdg-config")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(root, "xdg-config"),
		"XDG_DATA_HOME=" + filepath.Join(root, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(root, "xdg-state"),
	}
	return env, home, source, backup
}

func writeFixture(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func withEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	prefix := key + "="
	for _, item := range env {
		if !strings.HasPrefix(item, prefix) {
			out = append(out, item)
		}
	}
	return append(out, prefix+value)
}

func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	snapshot := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		key := path
		value := info.Mode().String() + ":" + info.ModTime().String()
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			value += ":" + target
		case info.Mode().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			value += ":" + string(data)
		}
		snapshot[key] = value
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func equalSnapshot(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for path, value := range a {
		if b[path] != value {
			return false
		}
	}
	return true
}

func TestE2ESlice3InitAndApply(t *testing.T) {
	bin := buildBinary(t)

	t.Run("init creates files and config and rerun preserves config", func(t *testing.T) {
		env, home, source, _ := planningEnv(t)
		code, _, stderr := runTeto(t, bin, env, "init")
		if code != 0 {
			t.Fatalf("init exit=%d stderr=%q", code, stderr)
		}
		if info, err := os.Stat(source); err != nil || !info.IsDir() {
			t.Fatalf("init did not create source files dir: %v", err)
		}
		var xdgConfig string
		for _, item := range env {
			if strings.HasPrefix(item, "XDG_CONFIG_HOME=") {
				xdgConfig = strings.TrimPrefix(item, "XDG_CONFIG_HOME=")
			}
		}
		configPath := filepath.Join(xdgConfig, "teto", "config.toml")
		if err := os.WriteFile(configPath, []byte("ignore = [\"*.tmp\"]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		code, _, stderr = runTeto(t, bin, env, "init")
		if code != 0 {
			t.Fatalf("init rerun exit=%d stderr=%q", code, stderr)
		}
		data, err := os.ReadFile(configPath)
		if err != nil || string(data) != "ignore = [\"*.tmp\"]\n" {
			t.Fatalf("init rerun altered config: %q %v", data, err)
		}
		_ = home
	})

	t.Run("dry-run changes nothing and creates no backup", func(t *testing.T) {
		env, home, source, backup := planningEnv(t)
		if err := os.RemoveAll(backup); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, source, ".gitconfig", "source")
		before := snapshotTree(t, filepath.Dir(home))
		code, stdout, stderr := runTeto(t, bin, env, "apply", "--dry-run")
		after := snapshotTree(t, filepath.Dir(home))
		if code != 0 {
			t.Fatalf("dry-run without conflict exit=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		if !strings.Contains(stdout, "Dry run") ||
			strings.Contains(stdout, "Applied") ||
			strings.Contains(stdout, "✓ created") ||
			strings.Contains(stdout, "- removed") ||
			strings.Contains(stdout, "! skipped") {
			t.Fatalf("dry-run apply used mutation wording:\n%s", stdout)
		}
		if !equalSnapshot(before, after) {
			t.Fatal("apply --dry-run modified the filesystem")
		}
		if _, err := os.Stat(backup); !os.IsNotExist(err) {
			t.Fatalf("dry-run created backup directory: %v", err)
		}
	})

	t.Run("apply skips conflicts and removes managed broken link", func(t *testing.T) {
		env, home, source, _ := planningEnv(t)
		writeFixture(t, source, ".config/nano/nanorc", "nano")
		writeFixture(t, source, ".gitconfig", "source git")
		if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("VERBATIM"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(source, "deleted"), filepath.Join(home, ".oldrc")); err != nil {
			t.Fatal(err)
		}
		sibling := filepath.Join(filepath.Dir(home), "teto-old")
		if err := os.MkdirAll(sibling, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(sibling, "deleted"), filepath.Join(home, ".external-broken")); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr := runTeto(t, bin, env, "apply", "--no-input")
		if code != 3 {
			t.Fatalf("apply exit=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		for _, text := range []string{"✓ created", "- removed", "! skipped"} {
			if !strings.Contains(stdout, text) {
				t.Errorf("apply stdout missing %q:\n%s", text, stdout)
			}
		}
		if !strings.Contains(stderr, "warn  nothing overwritten") {
			t.Fatalf("missing conflict warning: %q", stderr)
		}
		if data, err := os.ReadFile(filepath.Join(home, ".gitconfig")); err != nil || string(data) != "VERBATIM" {
			t.Fatalf("regular conflict altered: %q %v", data, err)
		}
		if _, err := os.Lstat(filepath.Join(home, ".oldrc")); !os.IsNotExist(err) {
			t.Fatalf("managed broken symlink was not removed: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(home, ".external-broken")); err != nil {
			t.Fatalf("external teto-old symlink was touched: %v", err)
		}
	})

	t.Run("rerun conflict still exits 3 and does not claim noop", func(t *testing.T) {
		env, home, source, _ := planningEnv(t)
		writeFixture(t, source, ".gitconfig", "source git")
		if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		code, stdout, _ := runTeto(t, bin, env, "apply", "--no-input")
		if code != 3 {
			t.Fatalf("conflict rerun exit=%d stdout=%q", code, stdout)
		}
		if strings.Contains(stdout, "Nothing to do") {
			t.Fatalf("conflict rerun falsely claimed noop:\n%s", stdout)
		}
	})

	t.Run("force backs up regular file and replaces with symlink", func(t *testing.T) {
		env, home, source, backup := planningEnv(t)
		writeFixture(t, source, ".gitconfig", "source git")
		if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("BACKUP ME"), 0o755); err != nil {
			t.Fatal(err)
		}
		code, stdout, _ := runTeto(t, bin, env, "apply", "--force")
		if code != 0 {
			t.Fatalf("forced apply exit=%d stdout=%q", code, stdout)
		}
		info, err := os.Lstat(filepath.Join(home, ".gitconfig"))
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("forced apply did not create symlink: %v", err)
		}
		link, err := os.Readlink(filepath.Join(home, ".gitconfig"))
		if err != nil || link != filepath.Join(source, ".gitconfig") {
			t.Fatalf("unexpected forced symlink: %q %v", link, err)
		}
		found := false
		err = filepath.WalkDir(backup, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.Name() == ".gitconfig" {
				data, readErr := os.ReadFile(path)
				if readErr == nil && string(data) == "BACKUP ME" {
					found = true
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			t.Fatal("forced apply did not create backup with identical content")
		}
	})

	t.Run("clean rerun is noop", func(t *testing.T) {
		env, home, source, _ := planningEnv(t)
		writeFixture(t, source, ".bashrc", "bash")
		if err := os.Symlink(filepath.Join(source, ".bashrc"), filepath.Join(home, ".bashrc")); err != nil {
			t.Fatal(err)
		}
		code, stdout, _ := runTeto(t, bin, env, "apply")
		if code != 0 || !strings.Contains(stdout, "✓ Nothing to do. Everything is up to date.") {
			t.Fatalf("idempotent apply code=%d stdout=%q", code, stdout)
		}
	})

	t.Run("force refuses directory conflict", func(t *testing.T) {
		env, home, source, _ := planningEnv(t)
		writeFixture(t, source, ".config", "cannot replace directory")
		if err := os.MkdirAll(filepath.Join(home, ".config"), 0o755); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr := runTeto(t, bin, env, "apply", "--force")
		if code != 1 {
			t.Fatalf("directory conflict exit=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		if info, err := os.Stat(filepath.Join(home, ".config")); err != nil || !info.IsDir() {
			t.Fatalf("directory was altered: %v", err)
		}
	})
}
