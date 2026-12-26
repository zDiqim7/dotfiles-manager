package ui

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
)

func TestShouldColor(t *testing.T) {
	tests := []struct {
		name    string
		tty     bool
		options ColorOptions
		noColor string
		teto    string
		term    string
		want    bool
	}{
		{name: "tty", tty: true, want: true},
		{name: "non-tty", tty: false, want: false},
		{name: "NO_COLOR", tty: true, noColor: "1", want: false},
		{name: "TETO_NO_COLOR", tty: true, teto: "1", want: false},
		{name: "dumb terminal", tty: true, term: "dumb", want: false},
		{name: "no-color flag", tty: true, options: ColorOptions{NoColor: true}, want: false},
		{name: "plain output", tty: true, options: ColorOptions{Plain: true}, want: false},
		{name: "json output", tty: true, options: ColorOptions{JSON: true}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shouldColor(tt.tty, tt.options, tt.noColor, tt.teto, tt.term)
			if got != tt.want {
				t.Fatalf("shouldColor() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStyleStripsANSIWhenColorIsDisabled(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "output")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	const input = "\x1b[38;2;1;2;3mcolored\x1b[0m"
	got := Style(file, input, Green, ColorOptions{})
	if strings.Contains(got, "\x1b[") || got != "colored" {
		t.Fatalf("Style() = %q, want ANSI-free text", got)
	}

	if got := StripANSI("a\x1b[1;31mb\x1b[0mc"); got != "abc" {
		t.Fatalf("StripANSI() = %q, want %q", got, "abc")
	}
}

func TestDetectTTYSeparately(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "stream")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	got := DetectTTY(file, file, file)
	if got.Stdin || got.Stdout || got.Stderr {
		t.Fatalf("regular files should not be detected as TTYs: %+v", got)
	}
}

func TestConfirm(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    bool
		wantErr bool
	}{
		{name: "lowercase y", input: "y\n", want: true},
		{name: "uppercase Y", input: "Y\n", want: true},
		{name: "yes", input: "yes\n", want: true},
		{name: "mixed case YES", input: "YeS\n", want: true},
		{name: "padded yes", input: "  yes  \n", want: true},
		{name: "n", input: "n\n", want: false},
		{name: "no", input: "no\n", want: false},
		{name: "empty enter", input: "\n", want: false},
		{name: "EOF", input: "", want: false},
		{name: "incomplete y at EOF", input: "y", want: false},
		{name: "interactive false", input: "y\n", want: false, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			interactive := tt.name != "interactive false"
			got, err := Confirm(strings.NewReader(tt.input), &out, interactive, "Remove? [y/N] ")
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error in non-interactive mode")
				}
				if out.Len() != 0 {
					t.Fatalf("non-interactive mode wrote prompt %q", out.String())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("Confirm() = %v, want %v", got, tt.want)
			}
			if out.String() != "Remove? [y/N] " {
				t.Fatalf("prompt = %q", out.String())
			}
		})
	}

	t.Run("write error", func(t *testing.T) {
		_, err := Confirm(strings.NewReader("y\n"), errWriter{}, true, "Remove? ")
		if err == nil {
			t.Fatal("expected write error")
		}
	})
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestCleanRenderers(t *testing.T) {
	home := "/home/alex"
	result := &CleanResult{
		Summary: map[string]int{"removed": 1, "clean": 0},
		Actions: []CleanAction{
			{Action: "removed", State: "broken_managed_symlink", Source: home + "/.local/share/teto/files/.oldrc", Target: home + "/.oldrc", Reason: "broken managed symlink"},
		},
	}

	var human bytes.Buffer
	if err := RenderClean(&human, result, PlanHuman, home, home, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(human.String(), "- removed") ||
		!strings.Contains(human.String(), ".oldrc") ||
		strings.Contains(human.String(), "\x1b[") {
		t.Fatalf("unexpected clean human output: %q", human.String())
	}

	dry := &CleanResult{DryRun: true, Actions: result.Actions, Summary: result.Summary}
	var dryHuman bytes.Buffer
	if err := RenderClean(&dryHuman, dry, PlanHuman, home, home, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"- clean", ".oldrc", "broken managed symlink"} {
		if !strings.Contains(dryHuman.String(), want) {
			t.Errorf("dry-run clean missing %q: %q", want, dryHuman.String())
		}
	}

	var noop bytes.Buffer
	if err := RenderClean(&noop, &CleanResult{Noop: true, Actions: []CleanAction{}}, PlanHuman, home, home, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(noop.String(), "✓ Nothing to clean. No broken managed symlinks.") {
		t.Fatalf("missing clean noop: %q", noop.String())
	}
	if strings.Contains(noop.String(), "\x1b[") {
		t.Fatalf("clean noop contains ANSI: %q", noop.String())
	}

	var plain bytes.Buffer
	if err := RenderClean(&plain, result, PlanPlain, home, home, false); err != nil {
		t.Fatal(err)
	}
	if plain.String() != "REMOVED\t~/.oldrc\n" {
		t.Fatalf("clean plain = %q", plain.String())
	}
	var dryPlain bytes.Buffer
	if err := RenderClean(&dryPlain, dry, PlanPlain, home, home, false); err != nil {
		t.Fatal(err)
	}
	if dryPlain.String() != "CLEAN\t~/.oldrc\n" {
		t.Fatalf("dry clean plain = %q", dryPlain.String())
	}

	var machine bytes.Buffer
	if err := RenderClean(&machine, result, PlanJSON, home, home, false); err != nil {
		t.Fatal(err)
	}
	raw := machine.String()
	if !strings.HasSuffix(raw, "\n") || strings.HasSuffix(raw, "\n\n") || strings.Contains(raw, "\x1b[") {
		t.Fatalf("bad clean JSON framing: %q", raw)
	}
	var payload struct {
		SchemaVersion int            `json:"schema_version"`
		Summary       map[string]int `json:"summary"`
		Actions       []CleanAction  `json:"actions"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("invalid clean JSON: %v\n%s", err, raw)
	}
	if payload.SchemaVersion != 1 || len(payload.Actions) != 1 ||
		payload.Actions[0].Target != "~/.oldrc" ||
		payload.Actions[0].Source != "~/.local/share/teto/files/.oldrc" {
		t.Fatalf("unexpected clean JSON: %+v", payload)
	}

	t.Setenv("NO_COLOR", "1")
	t.Setenv("TERM", "dumb")
	var noColor bytes.Buffer
	if err := RenderClean(&noColor, result, PlanHuman, home, home, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(noColor.String(), "\x1b[") {
		t.Fatalf("NO_COLOR clean contains ANSI: %q", noColor.String())
	}
}

func TestRestoreRenderers(t *testing.T) {
	home := "/home/alex"
	result := &RestoreResult{
		Summary: map[string]int{"restored": 1, "restore": 0},
		Actions: []RestoreAction{
			{Action: "restored", State: "managed_symlink", Source: home + "/.local/share/teto/files/.config/micro/settings.json", Target: home + "/.config/micro/settings.json"},
		},
	}

	var human bytes.Buffer
	if err := RenderRestore(&human, result, PlanHuman, home, home, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"✓ restored", ".config/micro/settings.json", "copied from files/.config/micro/settings.json"} {
		if !strings.Contains(human.String(), want) {
			t.Errorf("restore human missing %q: %q", want, human.String())
		}
	}
	if strings.Contains(human.String(), "\x1b[") {
		t.Fatalf("restore human contains ANSI: %q", human.String())
	}

	dry := &RestoreResult{DryRun: true, Actions: result.Actions, Summary: result.Summary}
	var dryHuman bytes.Buffer
	if err := RenderRestore(&dryHuman, dry, PlanHuman, home, home, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"+ restore", ".config/micro/settings.json", "would copy from files/.config/micro/settings.json", "teto plan", "conflict"} {
		if !strings.Contains(dryHuman.String(), want) {
			t.Errorf("dry restore human missing %q: %q", want, dryHuman.String())
		}
	}

	var plain bytes.Buffer
	if err := RenderRestore(&plain, result, PlanPlain, home, home, false); err != nil {
		t.Fatal(err)
	}
	if plain.String() != "RESTORED\t~/.config/micro/settings.json\n" {
		t.Fatalf("restore plain = %q", plain.String())
	}
	var dryPlain bytes.Buffer
	if err := RenderRestore(&dryPlain, dry, PlanPlain, home, home, false); err != nil {
		t.Fatal(err)
	}
	if dryPlain.String() != "RESTORE\t~/.config/micro/settings.json\n" {
		t.Fatalf("dry restore plain = %q", dryPlain.String())
	}

	var machine bytes.Buffer
	if err := RenderRestore(&machine, result, PlanJSON, home, home, false); err != nil {
		t.Fatal(err)
	}
	raw := machine.String()
	if !strings.HasSuffix(raw, "\n") || strings.HasSuffix(raw, "\n\n") || strings.Contains(raw, "\x1b[") {
		t.Fatalf("bad restore JSON framing: %q", raw)
	}
	var payload struct {
		SchemaVersion int             `json:"schema_version"`
		Summary       map[string]int  `json:"summary"`
		Actions       []RestoreAction `json:"actions"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("invalid restore JSON: %v\n%s", err, raw)
	}
	if payload.SchemaVersion != 1 || len(payload.Actions) != 1 ||
		payload.Actions[0].Target != "~/.config/micro/settings.json" ||
		payload.Actions[0].Source != "~/.local/share/teto/files/.config/micro/settings.json" {
		t.Fatalf("unexpected restore JSON: %+v", payload)
	}

	var empty bytes.Buffer
	if err := RenderRestore(&empty, &RestoreResult{Actions: []RestoreAction{}, Summary: map[string]int{}}, PlanHuman, home, home, true); err != nil {
		t.Fatal(err)
	}
	var emptyJSON bytes.Buffer
	if err := RenderRestore(&emptyJSON, &RestoreResult{Actions: []RestoreAction{}, Summary: map[string]int{}}, PlanJSON, home, home, true); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(emptyJSON.Bytes(), &payload); err != nil {
		t.Fatalf("empty restore JSON invalid: %v\n%s", err, emptyJSON.String())
	}

	t.Setenv("NO_COLOR", "1")
	var noColor bytes.Buffer
	if err := RenderRestore(&noColor, result, PlanHuman, home, home, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(noColor.String(), "\x1b[") {
		t.Fatalf("NO_COLOR restore contains ANSI: %q", noColor.String())
	}

	if err := RenderClean(&bytes.Buffer{}, nil, PlanHuman, home, home, false); err == nil {
		t.Fatal("expected nil clean result error")
	}
	if err := RenderRestore(&bytes.Buffer{}, nil, PlanHuman, home, home, false); err == nil {
		t.Fatal("expected nil restore result error")
	}
}
