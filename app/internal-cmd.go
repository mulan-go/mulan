package mulan

import (
	"fmt"
	"runtime/debug"

	"github.com/spf13/cobra"
)

func (m Meta) withBuildInfo() Meta {
	if m.Commit != "" && m.BuildAt != "" {
		return m
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range bi.Settings {
			if setting.Key == "vcs.revision" && m.Commit == "" {
				m.Commit = setting.Value
			}
			if setting.Key == "vcs.time" && m.BuildAt == "" {
				m.BuildAt = setting.Value
			}
		}
	}
	return m
}

func versionCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:     "version",
		Aliases: []string{"v"},
		Short:   "Show version",
		RunE: func(cmd *cobra.Command, _ []string) error {
			meta := app.Meta.withBuildInfo()
			out := cmd.OutOrStdout()
			for _, line := range []string{meta.Name, meta.CNName, meta.ID, meta.Version, meta.Commit, meta.BuildAt, meta.Description} {
				if line != "" {
					if _, err := fmt.Fprintln(out, line); err != nil {
						return err
					}
				}
			}
			return nil
		},
	}
}

// SetVersionCmd replaces the version command. Pass nil to restore the default.
func (app *App) SetVersionCmd(cmd *cobra.Command) *App {
	if app.cli.version != nil {
		app.cli.root.RemoveCommand(app.cli.version)
	}
	if cmd == nil {
		cmd = versionCmd(app)
	}
	app.cli.version = cmd
	app.cli.root.AddCommand(cmd)
	return app
}
