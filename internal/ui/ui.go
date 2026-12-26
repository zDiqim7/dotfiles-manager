// Package ui contains terminal detection and the CLI's restrained color theme.
package ui

import (
	"bufio"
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

type ApplyAction struct {
	Action string `json:"action"`
	State  string `json:"state"`
	Source string `json:"source"`
	Target string `json:"target"`
	Reason string `json:"reason,omitempty"`
	Backup string `json:"backup,omitempty"`
}

type ApplySummary struct {
	Created  int `json:"created"`
	Linked   int `json:"linked"`
	Removed  int `json:"removed"`
	Replaced int `json:"replaced"`
	Skipped  int `json:"skipped"`
}

type ApplyResult struct {
	Actions []ApplyAction
	Summary ApplySummary
	DryRun  bool
}

type AddAction struct {
	Action string `json:"action"`
	State  string `json:"state"`
	Source string `json:"source"`
	Target string `json:"target"`
	Reason string `json:"reason,omitempty"`
}

type AddResult struct {
	Summary map[string]int `json:"summary"`
	Actions []AddAction    `json:"actions"`
}

type CleanAction struct {
	Action string `json:"action"`
	State  string `json:"state"`
	Source string `json:"source"`
	Target string `json:"target"`
	Reason string `json:"reason,omitempty"`
}

type CleanResult struct {
	Summary map[string]int `json:"summary"`
	Actions []CleanAction  `json:"actions"`
	DryRun  bool
	Noop    bool
}

type RestoreAction struct {
	Action string `json:"action"`
	State  string `json:"state"`
	Source string `json:"source"`
	Target string `json:"target"`
	Reason string `json:"reason,omitempty"`
}

type RestoreResult struct {
	Summary map[string]int  `json:"summary"`
	Actions []RestoreAction `json:"actions"`
	DryRun  bool
}

func Confirm(in io.Reader, out io.Writer, isInteractive bool, prompt string) (bool, error) {
	if !isInteractive {
		return false, fmt.Errorf("confirmation unavailable in non-interactive mode")
	}
	if _, err := fmt.Fprint(out, prompt); err != nil {
		return false, err
	}
	reader := bufio.NewReader(in)
	answer, err := reader.ReadString('\n')
	if err != nil {
		return false, nil
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes", nil
}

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

func RenderAdd(w io.Writer, result *AddResult, format PlanFormat, home string, targetDir string, noColor bool) error {
	if result == nil {
		return fmt.Errorf("add result is required")
	}
	switch format {
	case PlanPlain:
		for _, action := range result.Actions {
			verb := strings.ToUpper(action.Action)
			if _, err := fmt.Fprintf(w, "%s\t%s\n", verb, abbreviate(action.Target, home)); err != nil {
				return err
			}
		}
		return nil
	case PlanJSON:
		actions := append([]AddAction(nil), result.Actions...)
		for i := range actions {
			actions[i].Source = abbreviate(actions[i].Source, home)
			actions[i].Target = abbreviate(actions[i].Target, home)
		}
		payload := struct {
			SchemaVersion int            `json:"schema_version"`
			Summary       map[string]int `json:"summary"`
			Actions       []AddAction    `json:"actions"`
		}{1, result.Summary, actions}
		encoder := json.NewEncoder(w)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		return encoder.Encode(payload)
	case PlanHuman:
		for _, action := range result.Actions {
			symbol, verb, color, detail := "?", action.Action, Text, ""
			switch action.Action {
			case "added":
				symbol, verb, color = "✓", "added", Green
				detail = "-> " + relativeSource(action.Source, targetDir)
			case "linked":
				symbol, verb, color = "=", "linked", Blue
				detail = "already linked"
			case "add":
				symbol, verb, color = "+", "add", Green
				detail = "-> " + relativeSource(action.Source, targetDir)
			}
			prefix := Style(w, symbol, color, ColorOptions{NoColor: noColor}) + " " +
				Style(w, verb, color, ColorOptions{NoColor: noColor}) +
				strings.Repeat(" ", max(0, 9-len(verb))) + "  "
			targetLabel := targetRelative(action.Target, targetDir)
			if detail == "" {
				if _, err := fmt.Fprintf(w, "%s%s\n", prefix, targetLabel); err != nil {
					return err
				}
			} else {
				if _, err := fmt.Fprintf(w, "%s%-24s    %s\n", prefix, targetLabel, detail); err != nil {
					return err
				}
			}
		}
		return nil
	default:
		return fmt.Errorf("unknown add format %d", format)
	}
}

func relativeSource(source, targetDir string) string {
	slash := filepath.ToSlash(source)
	index := strings.LastIndex(slash, "/files/")
	if index >= 0 {
		return "files/" + strings.TrimPrefix(slash[index+len("/files/"):], "/")
	}
	return source
}

func RenderClean(w io.Writer, result *CleanResult, format PlanFormat, home string, targetDir string, noColor bool) error {
	if result == nil {
		return fmt.Errorf("clean result is required")
	}
	switch format {
	case PlanPlain:
		for _, action := range result.Actions {
			verb := "REMOVED"
			if result.DryRun {
				verb = "CLEAN"
			}
			if _, err := fmt.Fprintf(w, "%s\t%s\n", verb, abbreviate(action.Target, home)); err != nil {
				return err
			}
		}
		return nil
	case PlanJSON:
		actions := append([]CleanAction(nil), result.Actions...)
		for i := range actions {
			actions[i].Source = abbreviate(actions[i].Source, home)
			actions[i].Target = abbreviate(actions[i].Target, home)
		}
		payload := struct {
			SchemaVersion int            `json:"schema_version"`
			Summary       map[string]int `json:"summary"`
			Actions       []CleanAction  `json:"actions"`
		}{1, result.Summary, actions}
		encoder := json.NewEncoder(w)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		return encoder.Encode(payload)
	case PlanHuman:
		if result.Noop {
			_, err := fmt.Fprintf(w, "%s %s\n",
				Style(w, "✓", Green, ColorOptions{NoColor: noColor}),
				Style(w, "Nothing to clean. No broken managed symlinks.", Green, ColorOptions{NoColor: noColor}),
			)
			return err
		}
		for _, action := range result.Actions {
			symbol, verb, color, detail := "-", "removed", Red, ""
			if result.DryRun {
				symbol, verb, color = "-", "clean", Red
				detail = "broken managed symlink"
			}
			prefix := Style(w, symbol, color, ColorOptions{NoColor: noColor}) + " " +
				Style(w, verb, color, ColorOptions{NoColor: noColor}) +
				strings.Repeat(" ", max(0, 9-len(verb))) + "  "
			targetLabel := targetRelative(action.Target, targetDir)
			if detail == "" {
				fmt.Fprintf(w, "%s%s\n", prefix, targetLabel)
			} else {
				fmt.Fprintf(w, "%s%-24s    %s\n", prefix, targetLabel, detail)
			}
		}
		return nil
	default:
		return fmt.Errorf("unknown clean format %d", format)
	}
}

func RenderRestore(w io.Writer, result *RestoreResult, format PlanFormat, home string, targetDir string, noColor bool) error {
	if result == nil {
		return fmt.Errorf("restore result is required")
	}
	switch format {
	case PlanPlain:
		for _, action := range result.Actions {
			verb := "RESTORED"
			if result.DryRun {
				verb = "RESTORE"
			}
			if _, err := fmt.Fprintf(w, "%s\t%s\n", verb, abbreviate(action.Target, home)); err != nil {
				return err
			}
		}
		return nil
	case PlanJSON:
		actions := append([]RestoreAction(nil), result.Actions...)
		for i := range actions {
			actions[i].Source = abbreviate(actions[i].Source, home)
			actions[i].Target = abbreviate(actions[i].Target, home)
		}
		payload := struct {
			SchemaVersion int             `json:"schema_version"`
			Summary       map[string]int  `json:"summary"`
			Actions       []RestoreAction `json:"actions"`
		}{1, result.Summary, actions}
		encoder := json.NewEncoder(w)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		return encoder.Encode(payload)
	case PlanHuman:
		for _, action := range result.Actions {
			symbol, verb, color := "✓", "restored", Green
			detail := "copied from " + relativeSource(action.Source, targetDir)
			if result.DryRun {
				symbol, verb, color = "+", "restore", Green
				detail = "would copy from " + relativeSource(action.Source, targetDir)
			}
			prefix := Style(w, symbol, color, ColorOptions{NoColor: noColor}) + " " +
				Style(w, verb, color, ColorOptions{NoColor: noColor}) +
				strings.Repeat(" ", max(0, 9-len(verb))) + "  "
			fmt.Fprintf(w, "%s%-24s    %s\n", prefix, targetRelative(action.Target, targetDir), detail)
		}
		if result.DryRun {
			fmt.Fprintln(w, "Nothing changed. teto plan will show this file as conflict unless removed from the repo.")
		}
		return nil
	default:
		return fmt.Errorf("unknown restore format %d", format)
	}
}

func RenderApply(w io.Writer, result *ApplyResult, format PlanFormat, home string, targetDir string, noColor bool) error {
	if result == nil {
		return fmt.Errorf("apply result is required")
	}
	switch format {
	case PlanPlain:
		for _, action := range result.Actions {
			verb := action.Action
			if result.DryRun {
				switch action.Action {
				case "created":
					verb = "create"
				case "removed":
					verb = "clean"
				case "skipped":
					verb = "skip"
				case "replaced":
					verb = "replace"
				}
			}
			if _, err := fmt.Fprintf(w, "%s\t%s\n", strings.ToUpper(verb), abbreviate(action.Target, home)); err != nil {
				return err
			}
		}
		return nil
	case PlanJSON:
		actions := append([]ApplyAction(nil), result.Actions...)
		for i := range actions {
			if result.DryRun {
				switch actions[i].Action {
				case "created":
					actions[i].Action = "create"
				case "removed":
					actions[i].Action = "clean"
				case "skipped":
					actions[i].Action = "skip"
				case "replaced":
					actions[i].Action = "replace"
				}
			}
			actions[i].Source = abbreviate(actions[i].Source, home)
			actions[i].Target = abbreviate(actions[i].Target, home)
			actions[i].Backup = abbreviate(actions[i].Backup, home)
		}
		payload := struct {
			SchemaVersion int           `json:"schema_version"`
			Summary       ApplySummary  `json:"summary"`
			Actions       []ApplyAction `json:"actions"`
		}{1, result.Summary, actions}
		encoder := json.NewEncoder(w)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		return encoder.Encode(payload)
	case PlanHuman:
		if result.Summary.Created == 0 && result.Summary.Linked == 0 &&
			result.Summary.Removed == 0 && result.Summary.Replaced == 0 &&
			result.Summary.Skipped == 0 {
			_, err := fmt.Fprintf(w, "%s %s\n",
				Style(w, "✓", Green, ColorOptions{NoColor: noColor}),
				Style(w, "Nothing to do. Everything is up to date.", Green, ColorOptions{NoColor: noColor}),
			)
			return err
		}
		width := 0
		targetLabels := make([]string, len(result.Actions))
		for i, action := range result.Actions {
			targetLabels[i] = targetRelative(action.Target, targetDir)
			if len(targetLabels[i]) > width {
				width = len(targetLabels[i])
			}
		}
		for i, action := range result.Actions {
			symbol, verb, color := "?", action.Action, Text
			if result.DryRun {
				switch action.Action {
				case "created":
					symbol, verb, color = "+", "create", Green
				case "linked":
					symbol, verb, color = "=", "linked", Blue
				case "skipped":
					symbol, verb, color = "!", "skip", Peach
				case "removed":
					symbol, verb, color = "-", "clean", Red
				case "replaced":
					symbol, verb, color = "+", "replace", Green
				}
			} else {
				switch action.Action {
				case "created":
					symbol, verb, color = "✓", "created", Green
				case "linked":
					symbol, verb, color = "=", "linked", Blue
				case "skipped":
					symbol, verb, color = "!", "skipped", Peach
				case "removed":
					symbol, verb, color = "-", "removed", Red
				case "replaced":
					symbol, verb, color = "✓", "replaced", Green
				}
			}
			prefix := Style(w, symbol, color, ColorOptions{NoColor: noColor}) + " " +
				Style(w, verb, color, ColorOptions{NoColor: noColor}) +
				strings.Repeat(" ", max(0, 9-len(verb))) + "  "
			detail := action.Reason
			if action.Backup != "" {
				detail = "backed up -> " + abbreviate(action.Backup, home)
			}
			if detail == "" {
				if _, err := fmt.Fprintf(w, "%s%-*s\n", prefix, width, targetLabels[i]); err != nil {
					return err
				}
			} else {
				if _, err := fmt.Fprintf(w, "%s%-*s    %s\n", prefix, width, targetLabels[i], detail); err != nil {
					return err
				}
			}
		}
		counts := []struct {
			count int
			name  string
			color string
		}{
			{result.Summary.Created, "created", Green},
			{result.Summary.Removed, "removed", Red},
			{result.Summary.Skipped, "skipped", Peach},
			{result.Summary.Linked, "linked", Blue},
			{result.Summary.Replaced, "replaced", Green},
		}
		if result.DryRun {
			fmt.Fprint(w, "\nDry run")
		} else {
			fmt.Fprint(w, "\nApplied")
		}
		first := true
		for _, item := range counts {
			if item.count == 0 {
				continue
			}
			name := item.name
			if result.DryRun {
				switch name {
				case "created":
					name = "create"
				case "removed":
					name = "clean"
				case "skipped":
					name = "skip"
				case "replaced":
					name = "replace"
				}
			}
			if first {
				fmt.Fprint(w, "  ")
				first = false
			} else {
				fmt.Fprint(w, " · ")
			}
			fmt.Fprint(w, Style(w, fmt.Sprintf("%d %s", item.count, name), item.color, ColorOptions{NoColor: noColor}))
		}
		fmt.Fprintln(w)
		return nil
	default:
		return fmt.Errorf("unknown apply format %d", format)
	}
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
