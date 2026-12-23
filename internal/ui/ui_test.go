package ui

import (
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
