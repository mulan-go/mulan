package mulan

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

func defaultAction(app *App) ActionFunc {
	return func(cmd *cobra.Command, _ []string) error {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(sig)

		ctx := cmd.Context()
		results := app.startServices()
		for {
			select {
			case err := <-results:
				// A service may return nil after starting a background worker.
				if err != nil {
					return errors.Join(err, app.Close())
				}
			case <-ctx.Done():
				return errors.Join(ctx.Err(), app.shutdownGracefully(ctx))
			case signal := <-sig:
				if signal == os.Interrupt {
					return app.Close()
				}
				return app.shutdownGracefully(ctx)
			}
		}
	}
}

func (app *App) shutdownGracefully(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return app.Shutdown(ctx)
}
