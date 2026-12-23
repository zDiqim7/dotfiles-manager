// Package ui contains terminal detection and the CLI's restrained color theme.
package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/term"

	"teto/internal/core"
)

const (
	Base     = "#1e1e2e"
	Mantle   = "#181825"
	Crust    = "#11111b"
	Surface0 = "#313244"
	Surface1 = "#45475a"
	Text     = "#cdd6f4"
	Subtext0 = "#a6adc8"
	Overlay0 = "#6c7086"
	Green    = "#a6e3a1"
	Blue     = "#89b4fa"
	Peach    = "#fab387"
	Yellow   = "#f9e2af"
	Red      = "#f38ba8"
	Sapphire = "#74c7ec"
	Mauve    = "#cba6f7"
	Teal     = "#94e2d5"
)

type ColorOptions struct {
	NoColor bool
	Plain   bool
	JSON    bool
}

type TTYState struct {
	Stdin  bool
	Stdout bool
	Stderr bool
}

type PlanFormat int

const (
	PlanHuman PlanFormat = iota
	PlanPlain
	PlanJSON
)

var ansiCSI = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)

func DetectTTY(stdin, stdout, stderr *os.File) TTYState {
	return TTYState{
		Stdin:  stdin != nil && term.IsTerminal(int(stdin.Fd())),
		Stdout: stdout != nil && term.IsTerminal(int(stdout.Fd())),
		Stderr: stderr != nil && term.IsTerminal(int(stderr.Fd())),
	}
}

func IsTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

func ColorEnabled(w io.Writer, options ColorOptions) bool {
	return shouldColor(
		IsTTY(w),
		options,
		os.Getenv("NO_COLOR"),
		os.Getenv("TETO_NO_COLOR"),
		os.Getenv("TERM"),
	)
}

func shouldColor(tty bool, options ColorOptions, noColor, tetoNoColor, termValue string) bool {
	if !tty || options.NoColor || options.Plain || options.JSON {
		return false
	}
	if noColor != "" || tetoNoColor != "" || termValue == "dumb" {
		return false
	}
	return true
}

func Style(w io.Writer, text, hex string, options ColorOptions) string {
	if !ColorEnabled(w, options) {
		return StripANSI(text)
	}
	r, g, b, ok := parseHex(hex)
	if !ok {
		return text
	}
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[0m", r, g, b, text)
}

func StripANSI(text string) string {
	return ansiCSI.ReplaceAllString(text, "")
}

// RenderPlan writes one of the user-facing plan formats to stdout.
func RenderPlan(w io.Writer, plan *core.Plan, format PlanFormat, home string, noColor bool) error {
	if plan == nil {
		return fmt.Errorf("plan is required")
	}
	switch format {
	case PlanPlain:
		return renderPlain(w, plan, home)
	case PlanJSON:
		return renderJSON(w, plan, home)
	case PlanHuman:
		return renderHuman(w, plan, home, noColor)
	default:
		return fmt.Errorf("unknown plan format %d", format)
	}
}

func renderHuman(w io.Writer, plan *core.Plan, home string, noColor bool) error {
	if _, err := fmt.Fprintf(w, "%s  ·  %s\n\n",
		Style(w, "source "+abbreviate(plan.SourceDir, home), Overlay0, ColorOptions{NoColor: noColor}),
		Style(w, "target "+abbreviate(plan.TargetDir, home), Overlay0, ColorOptions{NoColor: noColor}),
	); err != nil {
		return err
	}

	if plan.Summary.Create == 0 && plan.Summary.Conflict == 0 && plan.Summary.Clean == 0 {
		_, err := fmt.Fprintf(w, "%s %s\n",
			Style(w, "✓", Green, ColorOptions{NoColor: noColor}),
			Style(w, "Nothing to do. Everything is up to date.", Green, ColorOptions{NoColor: noColor}),
		)
		return err
	}

	targetLabels := make([]string, len(plan.Actions))
	width := 0
	for i, action := range plan.Actions {
		targetLabels[i] = targetRelative(action.Target, plan.TargetDir)
		if len(targetLabels[i]) > width {
			width = len(targetLabels[i])
		}
	}
	for i, action := range plan.Actions {
		symbol, color := actionPresentation(action.Action)
		verb := string(action.Action)
		linePrefix := Style(w, symbol, color, ColorOptions{NoColor: noColor}) + " " +
			Style(w, verb, color, ColorOptions{NoColor: noColor}) + strings.Repeat(" ", max(0, 8-len(verb))) + "  "
		detail := action.Reason
		if action.Action == core.ActionCreate {
			rel, err := filepath.Rel(plan.SourceDir, action.Source)
			if err != nil {
				return fmt.Errorf("format source path %q: %w", action.Source, err)
			}
			detail = "· " + filepath.ToSlash(filepath.Join(filepath.Base(plan.SourceDir), rel))
		}
		if _, err := fmt.Fprintf(w, "%s%-*s    %s\n", linePrefix, width, targetLabels[i], detail); err != nil {
			return err
		}
	}

	if _, err := fmt.Fprint(w, "\nPlan  "); err != nil {
		return err
	}
	counts := []struct {
		count int
		name  string
		color string
	}{
		{plan.Summary.Create, "create", Green},
		{plan.Summary.Linked, "linked", Blue},
		{plan.Summary.Conflict, "conflict", Peach},
		{plan.Summary.Clean, "clean", Red},
	}
	for i, item := range counts {
		if i > 0 {
			if _, err := fmt.Fprint(w, " · "); err != nil {
				return err
			}
		}
		label := fmt.Sprintf("%d %s", item.count, item.name)
		if _, err := fmt.Fprint(w, Style(w, label, item.color, ColorOptions{NoColor: noColor})); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintln(w); err != nil {
		return err
	}
	if plan.Summary.Conflict > 0 {
		_, err := fmt.Fprintln(w, "\nNothing changed. Resolve the conflict, then run teto apply")
		return err
	}
	return nil
}

func renderPlain(w io.Writer, plan *core.Plan, home string) error {
	for _, action := range plan.Actions {
		if _, err := fmt.Fprintf(w, "%s\t%s\n", strings.ToUpper(string(action.Action)), abbreviate(action.Target, home)); err != nil {
			return err
		}
	}
	return nil
}

func renderJSON(w io.Writer, plan *core.Plan, home string) error {
	type jsonAction struct {
		Action string `json:"action"`
		State  string `json:"state"`
		Source string `json:"source"`
		Target string `json:"target"`
		Reason string `json:"reason"`
	}
	payload := struct {
		SchemaVersion int          `json:"schema_version"`
		Summary       core.Summary `json:"summary"`
		Actions       []jsonAction `json:"actions"`
	}{
		SchemaVersion: 1,
		Summary:       plan.Summary,
		Actions:       make([]jsonAction, 0, len(plan.Actions)),
	}
	for _, action := range plan.Actions {
		payload.Actions = append(payload.Actions, jsonAction{
			Action: string(action.Action),
			State:  string(action.State),
			Source: abbreviate(action.Source, home),
			Target: abbreviate(action.Target, home),
			Reason: action.Reason,
		})
	}
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(payload)
}

func actionPresentation(action core.Action) (string, string) {
	switch action {
	case core.ActionCreate:
		return "+", Green
	case core.ActionLinked:
		return "=", Blue
	case core.ActionConflict:
		return "!", Peach
	case core.ActionClean:
		return "-", Red
	default:
		return "?", Text
	}
}

func abbreviate(path, home string) string {
	if home == "" || path == "" {
		return path
	}
	absPath, pathErr := filepath.Abs(path)
	absHome, homeErr := filepath.Abs(home)
	if pathErr != nil || homeErr != nil {
		return path
	}
	if resolvedHome, err := filepath.EvalSymlinks(absHome); err == nil {
		absHome = resolvedHome
	}
	rel, err := filepath.Rel(absHome, absPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return path
	}
	if rel == "." {
		return "~"
	}
	return filepath.Join("~", rel)
}

func targetRelative(path, targetDir string) string {
	rel, err := filepath.Rel(targetDir, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return path
	}
	return filepath.ToSlash(rel)
}

func parseHex(value string) (int, int, int, bool) {
	value = strings.TrimPrefix(value, "#")
	if len(value) != 6 {
		return 0, 0, 0, false
	}
	r, errR := strconv.ParseUint(value[0:2], 16, 8)
	g, errG := strconv.ParseUint(value[2:4], 16, 8)
	b, errB := strconv.ParseUint(value[4:6], 16, 8)
	if errR != nil || errG != nil || errB != nil {
		return 0, 0, 0, false
	}
	return int(r), int(g), int(b), true
}
