package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"teto/internal/config"
	"teto/internal/core"
	"teto/internal/exiterr"
	"teto/internal/ui"
)

const Version = "0.2.0"

// Options holds global persistent flags for a single CLI invocation.
type Options struct {
	Verbose      bool
	Quiet        bool
	Debug        bool
	DryRun       bool
	Yes          bool
	NoInput      bool
	JSON         bool
	Plain        bool
	NoColor      bool
	Config       string
	ShowVer      bool
	SourceDir    string
	BackupDir    string
	LoadedConfig *config.Config
}

// NewRootCmd creates a fresh Cobra root command tree for safe, isolated tests.
func NewRootCmd() *cobra.Command {
	opts := &Options{}

	rootCmd := &cobra.Command{
		Use:                        "teto",
		Short:                      "Minimal Go CLI dotfiles manager",
		Long:                       "A small, predictable dotfiles manager.",
		SilenceUsage:               true,
		SilenceErrors:              true,
		SuggestionsMinimumDistance: 2,
		Example: strings.TrimSpace(`
  teto init                        Create XDG config and dotfiles directory
  teto add ~/.bashrc               Move file into repo and symlink it back
  teto plan                        Preview pending symlink changes (read-only)
  teto apply --force               Apply changes, backing up conflicting files
  teto clean                       Remove broken symlinks managed by teto
  teto restore ~/.bashrc           Convert a managed symlink back to a file
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.ShowVer {
				fmt.Fprintf(cmd.OutOrStdout(), "teto v%s\n", Version)
				return nil
			}
			return cmd.Help()
		},
	}

	rootCmd.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if cmd == rootCmd {
			if err := writeRootHelp(cmd, opts); err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "error: unable to write help: %v\n", err)
			}
			return
		}
		if _, err := fmt.Fprint(cmd.OutOrStdout(), cmd.UsageString()); err != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "error: unable to write help: %v\n", err)
		}
	})

	// Global persistent flags (-v belongs strictly to --verbose; --version has no short flag).
	pf := rootCmd.PersistentFlags()
	pf.BoolVarP(&opts.Verbose, "verbose", "v", false, "Diagnostic logs to stderr")
	pf.BoolVarP(&opts.Quiet, "quiet", "q", false, "Suppress non-essential output on stderr")
	pf.BoolVarP(&opts.Debug, "debug", "d", false, "Show canonical paths, lstat details, and wrapped error causes")
	pf.BoolVarP(&opts.DryRun, "dry-run", "n", false, "Simulate actions without modifying disk")
	pf.BoolVarP(&opts.Yes, "yes", "y", false, "Auto-confirm destructive prompts")
	pf.BoolVar(&opts.NoInput, "no-input", false, "Never block waiting for stdin")
	pf.BoolVar(&opts.JSON, "json", false, "Machine-readable JSON output to stdout")
	pf.BoolVar(&opts.Plain, "plain", false, "Tab-separated plain text output to stdout")
	pf.BoolVar(&opts.NoColor, "no-color", false, "Disable ANSI colors")
	pf.StringVar(&opts.Config, "config", "", "Override config file path")

	// --version only (no -v shorthand).
	rootCmd.Flags().BoolVar(&opts.ShowVer, "version", false, "Print version information")

	rootCmd.MarkFlagsMutuallyExclusive("quiet", "verbose")
	rootCmd.MarkFlagsMutuallyExclusive("json", "plain")

	// Emit config loading warnings (e.g. unknown TOML keys) when running verbose/debug or on any command.
	rootCmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if opts.ShowVer || cmd.Name() == "completion" || cmd.Name() == "help" {
			return nil
		}
		if cmd.Parent() != nil && cmd.Parent().Name() == "completion" {
			return nil
		}
		noColor := opts.NoColor
		var noColorPtr *bool
		if cmd.Flags().Changed("no-color") {
			noColorPtr = &noColor
		}
		cfg, err := config.Load(config.DefaultOptions(config.Overrides{
			SourceDir: opts.SourceDir,
			BackupDir: opts.BackupDir,
			Config:    opts.Config,
			NoColor:   noColorPtr,
		}))
		if err != nil {
			return err
		}
		opts.LoadedConfig = cfg
		for _, w := range cfg.Warnings {
			fmt.Fprintln(cmd.ErrOrStderr(), w)
		}
		if opts.Debug {
			fmt.Fprintf(cmd.ErrOrStderr(), "debug: source=%s target=%s backup=%s tty_stderr=%v\n",
				cfg.SourceDir, cfg.TargetDir, cfg.BackupDir, isTTY(cmd.ErrOrStderr()))
		}
		return nil
	}

	rootCmd.AddCommand(
		newInitCmd(opts),
		newAddCmd(opts),
		newPlanCmd(opts),
		newApplyCmd(opts),
		newCleanCmd(opts),
		newRestoreCmd(opts),
	)

	// Return exiterr.CodeUsage for Cobra flag/arg errors cleanly.
	rootCmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return exiterr.Usage(err.Error(), "run 'teto --help' for usage and available flags", err)
	})

	return rootCmd
}

func newInitCmd(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create XDG config and dotfiles directory idempotently",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			return stubRun(cmd, opts, "init")
		},
	}
	cmd.Flags().StringVar(&opts.SourceDir, "source", "", "Override dotfiles source repository directory")
	return cmd
}

func newAddCmd(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add <path>",
		Short: "Move a file into the repo and symlink it back",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return stubRun(cmd, opts, "add")
		},
	}
	cmd.Flags().StringVar(&opts.SourceDir, "source", "", "Override dotfiles source repository directory")
	return cmd
}

func newPlanCmd(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "plan",
		Short: "Read-only preview of pending symlink actions",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.LoadedConfig == nil {
				return exiterr.Runtime("configuration was not loaded", "rerun teto plan", nil)
			}
			plan, err := core.BuildPlan(opts.LoadedConfig)
			if err != nil {
				if strings.Contains(err.Error(), "source directory") ||
					strings.Contains(err.Error(), "source files directory") ||
					strings.Contains(err.Error(), "source path") {
					return exiterr.Runtime("cannot read the dotfiles source directory", "Run teto init", err)
				}
				return exiterr.Runtime("failed to build plan", "check source and target directory permissions", err)
			}
			format := ui.PlanHuman
			switch {
			case opts.JSON:
				format = ui.PlanJSON
			case opts.Plain:
				format = ui.PlanPlain
			}
			noColor := opts.NoColor || opts.LoadedConfig.NoColor
			if err := ui.RenderPlan(cmd.OutOrStdout(), plan, format, os.Getenv("HOME"), noColor); err != nil {
				return exiterr.Runtime("failed to render plan", "check stdout and try again", err)
			}
			if plan.Summary.Conflict > 0 {
				return exiterr.Conflict("plan contains conflicts", "resolve conflicts before running teto apply", nil)
			}
			return nil
		},
	}
}

func newApplyCmd(opts *Options) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "apply",
		Short: "Execute planned symlink changes idempotently",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			_ = force
			return stubRun(cmd, opts, "apply")
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Back up conflicting regular files before replacing")
	cmd.Flags().StringVar(&opts.BackupDir, "backup-dir", "", "Override backup directory")
	return cmd
}

func newCleanCmd(opts *Options) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "clean",
		Short: "Remove broken symlinks pointing inside the teto repo",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			_ = force
			return stubRun(cmd, opts, "clean")
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Remove broken managed symlinks without prompting")
	return cmd
}

func newRestoreCmd(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "restore <path>",
		Short: "Convert a managed symlink back into a regular file",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return stubRun(cmd, opts, "restore")
		},
	}
}

func stubRun(cmd *cobra.Command, opts *Options, name string) error {
	if opts.Verbose && !opts.Quiet {
		fmt.Fprintf(cmd.ErrOrStderr(), "teto %s (stub)\n", name)
	}
	return nil
}

func exactArgs(n int) cobra.PositionalArgs {
	base := cobra.ExactArgs(n)
	return func(cmd *cobra.Command, args []string) error {
		if err := base(cmd, args); err != nil {
			return exiterr.Usage(err.Error(), fmt.Sprintf("run 'teto %s --help' for usage", cmd.Name()), err)
		}
		return nil
	}
}

func isTTY(w io.Writer) bool {
	return ui.IsTTY(w)
}

func writeRootHelp(cmd *cobra.Command, opts *Options) error {
	out := cmd.OutOrStdout()
	colorOptions := ui.ColorOptions{NoColor: opts.NoColor, Plain: opts.Plain, JSON: opts.JSON}
	style := func(text, color string) string { return ui.Style(out, text, color, colorOptions) }

	if _, err := fmt.Fprintln(out, cmd.Long); err != nil {
		return err
	}
	if _, err := fmt.Fprint(out, "\nUsage:\n  teto <command> [flags]\n\n"); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, "Examples:"); err != nil {
		return err
	}
	for _, example := range []string{
		"teto plan",
		"teto apply --force",
		"teto plan --json | jq .actions",
	} {
		if _, err := fmt.Fprintf(out, "  %s\n", example); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintln(out, "\nCommands:"); err != nil {
		return err
	}
	commands := [][2]string{
		{"init", "Create the source directory"},
		{"add", "Move a file in and link it back"},
		{"plan", "Preview changes. Touches nothing"},
		{"apply", "Create the links shown by plan"},
		{"clean", "Remove broken managed symlinks"},
		{"restore", "Put the original files back"},
		{"completion", "Generate shell completions"},
	}
	for _, row := range commands {
		padding := strings.Repeat(" ", max(0, 14-len(row[0])))
		if _, err := fmt.Fprintf(out, "  %s%s%s\n", style(row[0], ui.Red), padding, row[1]); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintln(out, "\nFlags:"); err != nil {
		return err
	}
	flags := [][2]string{
		{"-f, --force", "Replace existing files"},
		{"-n, --dry-run", "Preview without changing anything"},
		{"-y, --yes", "Answer yes to prompts"},
		{"-q, --quiet", "Print errors only"},
		{"-v, --verbose", "Print extra detail to stderr"},
		{"-d, --debug", "Show diagnostic details on stderr"},
		{"    --json", "Machine-readable output"},
		{"    --plain", "Stable, one action per line"},
		{"    --no-input", "Never prompt"},
		{"    --no-color", "Disable ANSI color"},
		{"    --config <file>", "Override config file"},
		{"    --version", "Print version and exit"},
		{"-h, --help", "Show help"},
	}
	for _, row := range flags {
		padding := strings.Repeat(" ", max(0, 22-len(row[0])))
		if _, err := fmt.Fprintf(out, "  %s%s%s\n", style(row[0], ui.Sapphire), padding, row[1]); err != nil {
			return err
		}
	}
	return nil
}

// Execute runs the root command with args and streams, returning the OS exit code.
func Execute(args []string, stdout, stderr io.Writer) int {
	cmd := NewRootCmd()
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetArgs(args)

	if err := cmd.Execute(); err != nil {
		code := exiterr.ExitCode(err)
		debug, _ := cmd.PersistentFlags().GetBool("debug")
		if _, ok := exiterr.As(err); ok {
			isConflictCommand := code == exiterr.CodeConflict &&
				len(args) > 0 && args[0] == "plan"
			if isConflictCommand {
				return code
			}
			if optsJSON, _ := cmd.Flags().GetBool("json"); optsJSON && code == exiterr.CodeConflict {
				return code
			}
			if optsPlain, _ := cmd.Flags().GetBool("plain"); optsPlain && code == exiterr.CodeConflict {
				return code
			}
			fmt.Fprint(stderr, exiterr.Format(err, debug))
			return code
		}
		// Cobra unknown command / usage errors carry suggestion text and should exit 2.
		if isUsageError(err) {
			fmt.Fprintf(stderr, "error: %s\n", err.Error())
			if !strings.Contains(err.Error(), "Did you mean") {
				fmt.Fprintln(stderr, "Hint: run 'teto --help' to see available commands.")
			}
			return exiterr.CodeUsage
		}
		fmt.Fprintf(stderr, "error: %s\n", err.Error())
		return exiterr.CodeRuntime
	}
	return exiterr.CodeOK
}

func isUsageError(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "unknown command") ||
		strings.Contains(msg, "unknown flag") ||
		strings.Contains(msg, "unknown shorthand flag") ||
		strings.Contains(msg, "if any flags in the group") ||
		strings.Contains(msg, "requires at least") ||
		strings.Contains(msg, "accepts ") ||
		strings.Contains(msg, "flag needs an argument")
}

