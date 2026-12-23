// Package ui contains terminal detection and the CLI's restrained color theme.
package ui

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/term"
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
