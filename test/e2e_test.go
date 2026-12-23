package test

import (
	"bytes"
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
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + filepath.Join(root, "home"),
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
		if !strings.Contains(stdout, "teto v0.2.0") {
			t.Fatalf("unexpected --version output: %q", stdout)
		}

		code, stdout, stderr = runTeto(t, bin, env, "-v", "plan")
		if code != 0 {
			t.Fatalf("-v plan exit %d, stderr: %s", code, stderr)
		}
		if strings.Contains(stdout, "teto v0.2.0") {
			t.Fatalf("-v should mean verbose, not version; stdout=%q", stdout)
		}
		if !strings.Contains(stderr, "teto plan (stub)") {
			t.Fatalf("expected verbose stub message on stderr, got %q", stderr)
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
			code, _, stderr := runTeto(t, bin, env, sub, "~/.bashrc")
			if code != 0 {
				t.Fatalf("%s with 1 arg: expected exit 0, got %d (stderr=%q)", sub, code, stderr)
			}
		}
	})

	t.Run("unknown TOML key warns on stderr", func(t *testing.T) {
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
