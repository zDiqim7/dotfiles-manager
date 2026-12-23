package ui

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"teto/internal/core"
)

func samplePlan() *core.Plan {
	home := "/home/alex"
	source := filepath.Join(home, ".local", "share", "teto", "files")
	return &core.Plan{
		SourceDir: source,
		TargetDir: home,
		Actions: []core.PlanAction{
			{Action: core.ActionCreate, State: core.StateAbsent, Source: filepath.Join(source, ".config", "nano", "nanorc"), Target: filepath.Join(home, ".config", "nano", "nanorc")},
			{Action: core.ActionLinked, State: core.StateManagedSymlink, Source: filepath.Join(source, ".bashrc"), Target: filepath.Join(home, ".bashrc"), Reason: "already linked"},
			{Action: core.ActionConflict, State: core.StateRegularFile, Source: filepath.Join(source, ".gitconfig"), Target: filepath.Join(home, ".gitconfig"), Reason: "regular file exists; use --force"},
			{Action: core.ActionClean, State: core.StateBrokenManagedSymlink, Source: filepath.Join(source, "oldrc"), Target: filepath.Join(home, ".oldrc"), Reason: "broken managed symlink"},
		},
		Summary: core.Summary{Create: 1, Linked: 1, Conflict: 1, Clean: 1},
	}
}

func TestRenderPlanHuman(t *testing.T) {
	var out bytes.Buffer
	if err := RenderPlan(&out, samplePlan(), PlanHuman, "/home/alex", true); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, line := range []string{
		"source ~/.local/share/teto/files  ·  target ~",
		"+ create    .config/nano/nanorc    · files/.config/nano/nanorc",
		"= linked    .bashrc                already linked",
		"! conflict  .gitconfig             regular file exists; use --force",
		"- clean     .oldrc                 broken managed symlink",
		"Plan  1 create · 1 linked · 1 conflict · 1 clean",
		"Nothing changed. Resolve the conflict, then run teto apply",
	} {
		if !strings.Contains(got, line) {
			t.Errorf("human output missing %q:\n%s", line, got)
		}
	}
	if strings.Contains(got, "\x1b[") {
		t.Fatalf("human output has ANSI escapes when noColor=true: %q", got)
	}
}

func TestRenderPlanPlain(t *testing.T) {
	var out bytes.Buffer
	if err := RenderPlan(&out, samplePlan(), PlanPlain, "/home/alex", false); err != nil {
		t.Fatal(err)
	}
	want := "CREATE\t~/.config/nano/nanorc\n" +
		"LINKED\t~/.bashrc\n" +
		"CONFLICT\t~/.gitconfig\n" +
		"CLEAN\t~/.oldrc\n"
	if got := out.String(); got != want {
		t.Fatalf("plain output:\n%q\nwant:\n%q", got, want)
	}
	if strings.Contains(out.String(), "\x1b[") {
		t.Fatal("plain output contains ANSI escapes")
	}
}

func TestRenderPlanJSON(t *testing.T) {
	var out bytes.Buffer
	if err := RenderPlan(&out, samplePlan(), PlanJSON, "/home/alex", false); err != nil {
		t.Fatal(err)
	}
	raw := out.String()
	if !strings.HasSuffix(raw, "\n") || strings.HasSuffix(raw, "\n\n") {
		t.Fatalf("JSON must end with exactly one newline: %q", raw)
	}
	if strings.Contains(raw, "\x1b[") {
		t.Fatal("JSON output contains ANSI escapes")
	}
	var got struct {
		SchemaVersion int          `json:"schema_version"`
		Summary       core.Summary `json:"summary"`
		Actions       []struct {
			Action string `json:"action"`
			State  string `json:"state"`
			Source string `json:"source"`
			Target string `json:"target"`
			Reason string `json:"reason"`
		} `json:"actions"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, raw)
	}
	if got.SchemaVersion != 1 || got.Summary.Conflict != 1 || len(got.Actions) != 4 {
		t.Fatalf("unexpected JSON output: %+v", got)
	}
	if got.Actions[2].Source != "~/.local/share/teto/files/.gitconfig" ||
		got.Actions[2].Target != "~/.gitconfig" ||
		got.Actions[2].Reason != "regular file exists; use --force" {
		t.Errorf("unexpected conflict JSON action: %+v", got.Actions[2])
	}
}

func TestRenderPlanNoColorKeepsMeaningfulSymbols(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	if err := RenderPlan(&out, samplePlan(), PlanHuman, "/home/alex", false); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if strings.Contains(got, "\x1b[") {
		t.Fatalf("NO_COLOR human output contains ANSI escapes: %q", got)
	}
	for _, symbol := range []string{"+ create", "= linked", "! conflict", "- clean"} {
		if !strings.Contains(got, symbol) {
			t.Errorf("NO_COLOR output lost symbol %q:\n%s", symbol, got)
		}
	}
}

func TestRenderPlanNoop(t *testing.T) {
	var out bytes.Buffer
	plan := samplePlan()
	plan.Actions = []core.PlanAction{
		{Action: core.ActionLinked, State: core.StateManagedSymlink, Target: "/home/alex/.bashrc", Reason: "already linked"},
	}
	plan.Summary = core.Summary{Linked: 1}
	if err := RenderPlan(&out, plan, PlanHuman, "/home/alex", true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "✓ Nothing to do. Everything is up to date.") {
		t.Fatalf("missing no-op message:\n%s", out.String())
	}
}

func TestRenderPlanPlainAndJSONIgnoreTerminalEnvironment(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TERM", "dumb")
	var plain, machine bytes.Buffer
	if err := RenderPlan(&plain, samplePlan(), PlanPlain, "/home/alex", false); err != nil {
		t.Fatal(err)
	}
	if err := RenderPlan(&machine, samplePlan(), PlanJSON, "/home/alex", false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain.String()+machine.String(), "\x1b[") {
		t.Fatal("machine formats contain ANSI escapes")
	}
	if os.Getenv("NO_COLOR") == "" {
		t.Fatal("test environment unexpectedly changed")
	}
}

func TestRenderApplyHumanPlainJSONAndNoop(t *testing.T) {
	home := "/home/alex"
	result := &ApplyResult{
		Actions: []ApplyAction{
			{Action: "created", Source: "/home/alex/.local/share/teto/files/.config/nano/nanorc", Target: "/home/alex/.config/nano/nanorc"},
			{Action: "removed", Target: "/home/alex/.oldrc", Reason: "broken managed symlink"},
			{Action: "skipped", Target: "/home/alex/.gitconfig", Reason: "regular file exists"},
		},
		Summary: ApplySummary{Created: 1, Removed: 1, Skipped: 1},
	}
	var human bytes.Buffer
	if err := RenderApply(&human, result, PlanHuman, home, home, true); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"✓ created", "- removed", "! skipped", "Applied  1 created · 1 removed · 1 skipped"} {
		if !strings.Contains(human.String(), text) {
			t.Errorf("apply human missing %q:\n%s", text, human.String())
		}
	}
	if strings.Contains(human.String(), "\x1b[") {
		t.Fatal("NO_COLOR apply human contains ANSI")
	}

	var plain bytes.Buffer
	if err := RenderApply(&plain, result, PlanPlain, home, home, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plain.String(), "CREATED\t~/.config/nano/nanorc") ||
		!strings.Contains(plain.String(), "REMOVED\t~/.oldrc") ||
		!strings.Contains(plain.String(), "SKIPPED\t~/.gitconfig") {
		t.Fatalf("unexpected apply plain:\n%s", plain.String())
	}

	var machine bytes.Buffer
	if err := RenderApply(&machine, result, PlanJSON, home, home, true); err != nil {
		t.Fatal(err)
	}
	var payload struct {
		SchemaVersion int           `json:"schema_version"`
		Summary       ApplySummary  `json:"summary"`
		Actions       []ApplyAction `json:"actions"`
	}
	if err := json.Unmarshal(machine.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.SchemaVersion != 1 || payload.Summary.Created != 1 || len(payload.Actions) != 3 {
		t.Fatalf("unexpected apply JSON: %+v", payload)
	}

	var noop bytes.Buffer
	if err := RenderApply(&noop, &ApplyResult{}, PlanHuman, home, home, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(noop.String(), "✓ Nothing to do. Everything is up to date.") {
		t.Fatalf("missing apply noop output:\n%s", noop.String())
	}
}

func TestRenderApplyDryRunUsesPreviewWording(t *testing.T) {
	result := &ApplyResult{
		DryRun: true,
		Actions: []ApplyAction{
			{Action: "created", Target: "/home/alex/.config/nano/nanorc"},
			{Action: "removed", Target: "/home/alex/.oldrc"},
			{Action: "skipped", Target: "/home/alex/.gitconfig", Reason: "regular file exists"},
		},
		Summary: ApplySummary{Created: 1, Removed: 1, Skipped: 1},
	}
	var out bytes.Buffer
	if err := RenderApply(&out, result, PlanHuman, "/home/alex", "/home/alex", true); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{
		"+ create", "- clean", "! skip", "Dry run  1 create · 1 clean · 1 skip",
	} {
		if !strings.Contains(out.String(), text) {
			t.Errorf("dry-run apply missing %q:\n%s", text, out.String())
		}
	}
	for _, pastTense := range []string{"✓ created", "- removed", "! skipped", "Applied"} {
		if strings.Contains(out.String(), pastTense) {
			t.Errorf("dry-run apply contains past-tense wording %q:\n%s", pastTense, out.String())
		}
	}
}

func TestRenderAddHumanPlainJSONAndNoop(t *testing.T) {
	home := "/home/alex"
	result := &AddResult{
		Summary: map[string]int{"added": 1, "linked": 1, "add": 1},
		Actions: []AddAction{
			{Action: "added", Source: "/home/alex/.local/share/teto/files/.config/nano/nanorc", Target: "/home/alex/.config/nano/nanorc"},
			{Action: "linked", Source: "/home/alex/.local/share/teto/files/.bashrc", Target: "/home/alex/.bashrc"},
			{Action: "add", Source: "/home/alex/.local/share/teto/files/.gitconfig", Target: "/home/alex/.gitconfig"},
		},
	}
	var human bytes.Buffer
	if err := RenderAdd(&human, result, PlanHuman, home, home, true); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"✓ added", "= linked", "+ add"} {
		if !strings.Contains(human.String(), text) {
			t.Errorf("add human missing %q:\n%s", text, human.String())
		}
	}
	if strings.Contains(human.String(), "\x1b[") {
		t.Fatal("NO_COLOR add human contains ANSI")
	}
	var plain bytes.Buffer
	if err := RenderAdd(&plain, result, PlanPlain, home, home, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plain.String(), "ADDED\t~/.config/nano/nanorc") ||
		!strings.Contains(plain.String(), "LINKED\t~/.bashrc") ||
		!strings.Contains(plain.String(), "ADD\t~/.gitconfig") {
		t.Fatalf("unexpected add plain:\n%s", plain.String())
	}
	var machine bytes.Buffer
	if err := RenderAdd(&machine, result, PlanJSON, home, home, true); err != nil {
		t.Fatal(err)
	}
	var payload struct {
		SchemaVersion int            `json:"schema_version"`
		Summary       map[string]int `json:"summary"`
		Actions       []AddAction    `json:"actions"`
	}
	if err := json.Unmarshal(machine.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.SchemaVersion != 1 || len(payload.Actions) != 3 {
		t.Fatalf("unexpected add JSON: %+v", payload)
	}
}
