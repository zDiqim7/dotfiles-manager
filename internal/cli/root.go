package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"teto/internal/config"
	"teto/internal/core"
	"teto/internal/exiterr"
	"teto/internal/fsops"
	"teto/internal/pathutil"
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
  teto restore ~/.config/micro/settings.json  Convert a managed symlink back to a file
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
			if opts.LoadedConfig == nil {
				return exiterr.Runtime("configuration was not loaded", "rerun teto init", nil)
			}
			if err := fsops.EnsureInit(opts.LoadedConfig, fsops.InitOptions{DryRun: opts.DryRun}); err != nil {
				return exiterr.Runtime("failed to initialize teto", "check directory permissions", err)
			}
			return nil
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
			if opts.LoadedConfig == nil {
				return exiterr.Runtime("configuration was not loaded", "rerun teto add", nil)
			}
			result, err := fsops.AddFile(opts.LoadedConfig, args[0], fsops.AddOptions{DryRun: opts.DryRun})
			if err != nil {
				var addErr *fsops.AddError
				if errors.As(err, &addErr) {
					return exiterr.Wrap(addErr.Code, addErr.Message, addErr.Hint, addErr.Cause)
				}
				return exiterr.Runtime("failed to add file", "check source and target permissions", err)
			}
			action := ui.AddAction{Action: string(result.Status), Source: result.Source, Target: result.Target}
			if result.Status == fsops.AddStatusLinked {
				action.Action = "linked"
			}
			format := ui.PlanHuman
			switch {
			case opts.JSON:
				format = ui.PlanJSON
			case opts.Plain:
				format = ui.PlanPlain
			}
			noColor := opts.NoColor || opts.LoadedConfig.NoColor
			uiResult := &ui.AddResult{
				Summary: map[string]int{"added": 0, "linked": 0, "add": 0},
				Actions: []ui.AddAction{action},
			}
			switch result.Status {
			case fsops.AddStatusAdded:
				uiResult.Summary["added"] = 1
			case fsops.AddStatusLinked:
				uiResult.Summary["linked"] = 1
			case fsops.AddStatusDryRun:
				uiResult.Summary["add"] = 1
			}
			if err := ui.RenderAdd(cmd.OutOrStdout(), uiResult, format, os.Getenv("HOME"), opts.LoadedConfig.TargetDir, noColor); err != nil {
				return exiterr.Runtime("failed to render add output", "check stdout and try again", err)
			}
			return nil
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
			if opts.LoadedConfig == nil {
				return exiterr.Runtime("configuration was not loaded", "rerun teto apply", nil)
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

			result := &ui.ApplyResult{Actions: make([]ui.ApplyAction, 0)}
			result.DryRun = opts.DryRun
			skippedTargets := make([]string, 0)
			timestamp := time.Now().Format("20060102-150405")

			for _, action := range plan.Actions {
				switch action.Action {
				case core.ActionLinked:
					// Idempotent apply: linked targets are not pending mutations.
					continue
				case core.ActionCreate:
					if opts.DryRun {
						result.Actions = append(result.Actions, ui.ApplyAction{
							Action: "created", State: "absent", Source: action.Source, Target: action.Target,
						})
						result.Summary.Created++
						continue
					}
					if err := fsops.ApplyCreate(action.Source, action.Target); err != nil {
						return exiterr.Runtime("apply failed", "check target permissions and rerun", err)
					}
					result.Actions = append(result.Actions, ui.ApplyAction{
						Action: "created", State: "absent", Source: action.Source, Target: action.Target,
					})
					result.Summary.Created++
				case core.ActionClean:
					if opts.DryRun {
						result.Actions = append(result.Actions, ui.ApplyAction{
							Action: "removed", State: string(action.State), Source: action.Source, Target: action.Target,
						})
						result.Summary.Removed++
						continue
					}
					if err := fsops.RemoveBrokenManagedSymlink(plan.SourceDir, action.Target); err != nil {
						return exiterr.Runtime("apply failed", "rerun plan and verify the target has not changed", err)
					}
					result.Actions = append(result.Actions, ui.ApplyAction{
						Action: "removed", State: string(action.State), Source: action.Source, Target: action.Target,
					})
					result.Summary.Removed++
				case core.ActionConflict:
					if opts.DryRun {
						if force {
							result.Actions = append(result.Actions, ui.ApplyAction{
								Action: "replaced", State: string(action.State), Source: action.Source, Target: action.Target,
							})
							result.Summary.Replaced++
						} else {
							result.Actions = append(result.Actions, ui.ApplyAction{
								Action: "skipped", State: string(action.State), Source: action.Source, Target: action.Target, Reason: reasonShort(action.Reason),
							})
							result.Summary.Skipped++
							skippedTargets = append(skippedTargets, action.Target)
						}
						continue
					}
					if !force {
						approved := false
						if !opts.NoInput && !opts.Yes && !opts.JSON && !opts.Plain {
							if f, ok := cmd.InOrStdin().(*os.File); ok && term.IsTerminal(int(f.Fd())) {
								targetLabel := abbreviateTarget(action.Target, plan.TargetDir)
								fmt.Fprintf(cmd.ErrOrStderr(), "Replace conflict %s? [y/N] ", targetLabel)
								reader := bufio.NewReader(cmd.InOrStdin())
								answer, _ := reader.ReadString('\n')
								answer = strings.TrimSpace(strings.ToLower(answer))
								approved = answer == "y" || answer == "yes"
							}
						}
						if !approved {
							result.Actions = append(result.Actions, ui.ApplyAction{
								Action: "skipped", State: string(action.State), Source: action.Source, Target: action.Target, Reason: reasonShort(action.Reason),
							})
							result.Summary.Skipped++
							skippedTargets = append(skippedTargets, action.Target)
							continue
						}
					}
					info, err := os.Lstat(action.Target)
					if err != nil {
						return exiterr.Runtime("apply failed", "rerun plan and verify the target has not changed", err)
					}
					if info.IsDir() {
						return exiterr.Runtime("refused to overwrite directory", "move the directory manually, then rerun teto apply", nil)
					}
					if err := verifyConflictState(action, plan.SourceDir); err != nil {
						return exiterr.Runtime("TOCTOU refusal", "rerun teto plan and verify the target state", err)
					}
					backup, err := fsops.BackupTarget(action.Target, plan.TargetDir, opts.LoadedConfig.BackupDir, timestamp, plan.SourceDir)
					if err != nil {
						return exiterr.Runtime("apply failed", "check target permissions and rerun", err)
					}
					if err := fsops.ReplaceWithSymlink(action.Source, action.Target); err != nil {
						return exiterr.Runtime("apply failed", "check target permissions and rerun", err)
					}
					result.Actions = append(result.Actions, ui.ApplyAction{
						Action: "replaced", State: string(action.State), Source: action.Source, Target: action.Target, Backup: backup,
					})
					result.Summary.Replaced++
				}
			}

			format := ui.PlanHuman
			switch {
			case opts.JSON:
				format = ui.PlanJSON
			case opts.Plain:
				format = ui.PlanPlain
			}
			noColor := opts.NoColor || opts.LoadedConfig.NoColor
			if err := ui.RenderApply(cmd.OutOrStdout(), result, format, os.Getenv("HOME"), plan.TargetDir, noColor); err != nil {
				return exiterr.Runtime("failed to render apply output", "check stdout and try again", err)
			}
			if len(skippedTargets) > 0 && !opts.JSON && !opts.Plain {
				targets := make([]string, len(skippedTargets))
				for i, target := range skippedTargets {
					targets[i] = abbreviateTarget(target, plan.TargetDir)
				}
				fmt.Fprintf(cmd.ErrOrStderr(), "warn  nothing overwritten. Rerun with --force to replace %s\n", strings.Join(targets, ", "))
			}
			if len(skippedTargets) > 0 {
				return exiterr.Conflict("plan contains conflicts", "resolve conflicts or rerun with --force", nil)
			}
			return nil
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
			if opts.LoadedConfig == nil {
				return exiterr.Runtime("configuration was not loaded", "rerun teto clean", nil)
			}
			result, err := fsops.CleanBrokenLinks(opts.LoadedConfig, fsops.CleanOptions{DryRun: true})
			if err != nil {
				if strings.Contains(err.Error(), "source") {
					return exiterr.Runtime("cannot read the dotfiles source directory", "Run teto init", err)
				}
				return exiterr.Runtime("failed to clean broken links", "rerun plan and verify the targets", err)
			}
			if len(result.Actions) > 0 && !opts.DryRun && !opts.Yes && !force {
				interactive := false
				if f, ok := cmd.InOrStdin().(*os.File); ok {
					interactive = term.IsTerminal(int(f.Fd()))
				}
				if opts.NoInput || opts.JSON || opts.Plain || !interactive {
					fmt.Fprintln(cmd.ErrOrStderr(), "clean requires confirmation. Rerun with --yes to remove them")
					return exiterr.New(exiterr.CodeRuntime, "broken managed symlinks were not removed", "Rerun with --yes to remove them")
				}
				for _, action := range result.Actions {
					fmt.Fprintf(cmd.ErrOrStderr(), "  %s\n", abbreviateTarget(action.Target, opts.LoadedConfig.TargetDir))
				}
				approved, err := ui.Confirm(cmd.InOrStdin(), cmd.ErrOrStderr(), true, fmt.Sprintf("Remove %d broken symlink(s)? [y/N] ", len(result.Actions)))
				if err != nil {
					return exiterr.Runtime("failed to read confirmation", "rerun with --yes or --no-input", err)
				}
				if !approved {
					fmt.Fprintln(cmd.ErrOrStderr(), "clean declined")
					return exiterr.New(exiterr.CodeRuntime, "clean declined", "rerun with --yes to remove broken managed symlinks")
				}
				result, err = fsops.CleanBrokenLinks(opts.LoadedConfig, fsops.CleanOptions{})
				if err != nil {
					return exiterr.Runtime("failed to clean broken links", "rerun plan and verify the targets", err)
				}
			}
			if len(result.Actions) > 0 && !opts.DryRun && (opts.Yes || force) {
				result, err = fsops.CleanBrokenLinks(opts.LoadedConfig, fsops.CleanOptions{})
				if err != nil {
					return exiterr.Runtime("failed to clean broken links", "rerun plan and verify the targets", err)
				}
			}
			format := ui.PlanHuman
			switch {
			case opts.JSON:
				format = ui.PlanJSON
			case opts.Plain:
				format = ui.PlanPlain
			}
			uiResult := &ui.CleanResult{
				Summary: map[string]int{"removed": len(result.Actions), "clean": len(result.Actions)},
				Actions: make([]ui.CleanAction, 0, len(result.Actions)),
				DryRun:  result.DryRun,
				Noop:    result.Noop,
			}
			for _, action := range result.Actions {
				uiResult.Actions = append(uiResult.Actions, ui.CleanAction{
					Action: "removed", State: string(action.State), Source: action.Source, Target: action.Target, Reason: action.Reason,
				})
			}
			noColor := opts.NoColor || opts.LoadedConfig.NoColor
			if err := ui.RenderClean(cmd.OutOrStdout(), uiResult, format, os.Getenv("HOME"), opts.LoadedConfig.TargetDir, noColor); err != nil {
				return exiterr.Runtime("failed to render clean output", "check stdout and try again", err)
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Remove broken managed symlinks without prompting")
	cmd.Flags().BoolVarP(&opts.Yes, "yes", "y", false, "Remove broken managed symlinks without prompting")
	cmd.Flags().BoolVar(&opts.NoInput, "no-input", false, "Never prompt")
	cmd.Flags().BoolVarP(&opts.DryRun, "dry-run", "n", false, "Preview without changing disk")
	cmd.Flags().BoolVar(&opts.JSON, "json", false, "Machine-readable JSON output")
	cmd.Flags().BoolVar(&opts.Plain, "plain", false, "Tab-separated plain output")
	cmd.Flags().BoolVar(&opts.NoColor, "no-color", false, "Disable ANSI colors")
	cmd.Flags().StringVar(&opts.SourceDir, "source", "", "Override dotfiles source repository directory")
	return cmd
}

func newRestoreCmd(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "restore <path>",
		Short: "Convert a managed symlink back into a regular file",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.LoadedConfig == nil {
				return exiterr.Runtime("configuration was not loaded", "rerun teto restore", nil)
			}
			result, err := fsops.RestoreFile(opts.LoadedConfig, args[0], fsops.RestoreOptions{DryRun: opts.DryRun})
			if err != nil {
				var addErr *fsops.AddError
				if errors.As(err, &addErr) {
					return exiterr.Wrap(addErr.Code, addErr.Message, addErr.Hint, addErr.Cause)
				}
				return exiterr.Runtime("failed to restore file", "check source and target permissions", err)
			}
			format := ui.PlanHuman
			switch {
			case opts.JSON:
				format = ui.PlanJSON
			case opts.Plain:
				format = ui.PlanPlain
			}
			action := ui.RestoreAction{
				Action: "restored",
				State:  "managed_symlink",
				Source: result.Source,
				Target: result.Target,
			}
			if result.DryRun {
				action.Action = "restore"
			}
			uiResult := &ui.RestoreResult{
				Summary: map[string]int{"restored": 1, "restore": 0},
				Actions: []ui.RestoreAction{action},
				DryRun:  result.DryRun,
			}
			noColor := opts.NoColor || opts.LoadedConfig.NoColor
			if err := ui.RenderRestore(cmd.OutOrStdout(), uiResult, format, os.Getenv("HOME"), opts.LoadedConfig.TargetDir, noColor); err != nil {
				return exiterr.Runtime("failed to render restore output", "check stdout and try again", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&opts.SourceDir, "source", "", "Override dotfiles source repository directory")
	cmd.Flags().BoolVarP(&opts.DryRun, "dry-run", "n", false, "Preview without changing disk")
	cmd.Flags().BoolVar(&opts.JSON, "json", false, "Machine-readable JSON output")
	cmd.Flags().BoolVar(&opts.Plain, "plain", false, "Tab-separated plain output")
	cmd.Flags().BoolVar(&opts.NoColor, "no-color", false, "Disable ANSI colors")
	return cmd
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
			if code == exiterr.CodeConflict {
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

func reasonShort(reason string) string {
	switch reason {
	case "regular file exists; use --force":
		return "regular file exists"
	case "directory exists":
		return "directory exists"
	case "external symlink exists":
		return "external symlink exists"
	default:
		return reason
	}
}

func abbreviateTarget(path, targetDir string) string {
	rel, err := filepath.Rel(targetDir, path)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		if rel == "." {
			return "~"
		}
		return filepath.Join("~", rel)
	}
	return path
}

func verifyConflictState(action core.PlanAction, sourceDir string) error {
	info, err := os.Lstat(action.Target)
	if err != nil {
		return fmt.Errorf("inspect target %q: %w", action.Target, err)
	}
	if action.State == core.StateDirectory {
		if info.IsDir() {
			return nil
		}
		return fmt.Errorf("target %q drifted from directory to %s", action.Target, info.Mode().String())
	}
	if action.State == core.StateRegularFile {
		if info.Mode().IsRegular() {
			return nil
		}
		return fmt.Errorf("target %q drifted from regular file to %s", action.Target, info.Mode().String())
	}
	if action.State == core.StateExternalSymlink {
		if info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("target %q drifted from external symlink", action.Target)
		}
		inside, err := pathutil.IsInsideDir(sourceDir, action.Target)
		if err != nil {
			return err
		}
		if inside {
			return fmt.Errorf("target %q drifted to managed symlink", action.Target)
		}
		return nil
	}
	if action.State == core.StateManagedSymlink {
		if info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("target %q drifted from managed symlink", action.Target)
		}
		inside, err := pathutil.IsInsideDir(sourceDir, action.Target)
		if err != nil {
			return err
		}
		if !inside {
			return fmt.Errorf("target %q drifted to external symlink", action.Target)
		}
		return nil
	}
	return fmt.Errorf("unsupported conflict state %q", action.State)
}
