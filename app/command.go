package mulan

import (
	"context"
	"sync/atomic"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"go.uber.org/zap"
)

// ActionFunc replaces the default service runner on the root command.
type ActionFunc func(cmd *cobra.Command, args []string) error

type commandLine struct {
	root      *cobra.Command
	version   *cobra.Command
	debug     int
	executing atomic.Bool
	action    ActionFunc
}

func (cli *commandLine) init(meta *Meta, run ActionFunc) {
	cli.root = &cobra.Command{
		Use:               meta.Name,
		Short:             meta.Description,
		CompletionOptions: cobra.CompletionOptions{HiddenDefaultCmd: true},
		SilenceErrors:     true,
		SilenceUsage:      true,
		RunE:              run,
	}
	flags := cli.root.PersistentFlags()
	flags.StringP("config", "c", "", "config file")
	flags.CountVarP(&cli.debug, "debug", "d", "debug mode")
}

func (app *App) RootCmd() *cobra.Command { return app.cli.root }

func (app *App) AddCommand(cmd ...*cobra.Command) *App {
	for _, c := range cmd {
		if c.Name() == "version" || c.HasAlias("version") || c.Name() == "v" || c.HasAlias("v") {
			app.log.Warn("internal command cannot be added", zap.String("command", c.Use))
			continue
		}
		app.cli.root.AddCommand(c)
	}
	return app
}

// AddFlagSet registers local flags on the root command.
func (app *App) AddFlagSet(fs ...*pflag.FlagSet) *App {
	for _, f := range fs {
		app.cli.root.Flags().AddFlagSet(f)
	}
	return app
}

// BindFlags enables configuration binding for all root flags, including flags
// registered after this call.
func (app *App) BindFlags() *App {
	app.config.bindFlags = true
	return app
}

// Execute runs the CLI. Only the root command loads configuration, runs
// pre-init and starts services or the supplied action.
func (app *App) Execute(ctx context.Context, action ...ActionFunc) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !app.cli.executing.CompareAndSwap(false, true) {
		return ErrAlreadyRunning
	}
	defer app.cli.executing.Store(false)
	if len(action) > 0 {
		app.cli.action = action[0]
		defer func() { app.cli.action = nil }()
	}
	// Cobra stores the inherited context on the selected subcommand and
	// only inherits again if it is nil. Leave explicit command contexts alone.
	defer app.cli.root.SetContext(app.cli.root.Context())
	execCtx := &commandContext{ctx}
	cmd, err := app.cli.root.ExecuteContextC(execCtx)
	if cmd != nil && cmd != app.cli.root && cmd.Context() == execCtx {
		cmd.SetContext(nil)
	}
	return err
}

// The pointer identifies this execution even for non-comparable contexts.
type commandContext struct{ context.Context }

func (app *App) runRoot(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := app.config.load(app.Name, cmd.Flags()); err != nil {
		app.log.Error("Failed to load config", zap.Error(err))
		return err
	}
	app.log.Info("Config loaded", zap.String("source", app.config.source.ConfigFileUsed()))
	if app.preInit != nil {
		if err := app.preInit(ctx); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if app.cli.action != nil {
		return app.cli.action(cmd, args)
	}
	return app.serveWithSignals(ctx)
}
