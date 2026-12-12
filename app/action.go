package mulan

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"go.uber.org/zap"
)

func (app *App) serveWithSignals(ctx context.Context) error {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	var log *zap.Logger
	if app.cli.debug > 0 {
		log = app.log
	}
	return app.lifecycle.serve(ctx, signals, log)
}

func (g *serviceGroup) serve(ctx context.Context, signals <-chan os.Signal, log *zap.Logger) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	run, err := g.start(log)
	if err != nil {
		return err
	}
	defer g.active.Store(nil)

	// The CLI also hosts services that return after launching background work.
	// Direct callers wait only for the registered Serve methods to return.
	for remaining := len(g.services); remaining > 0 || signals != nil; {
		select {
		case err := <-run.results:
			if err != nil {
				return run.fail(err)
			}
			remaining--
		case <-run.stopped:
			return run.stopErr
		case <-ctx.Done():
			return errors.Join(ctx.Err(), g.shutdownGracefully(ctx))
		case sig := <-signals:
			if sig == os.Interrupt {
				return g.close()
			}
			return g.shutdownGracefully(ctx)
		}
	}
	if run.stopping.Load() {
		return run.waitForStop()
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(err, g.shutdownGracefully(ctx))
	}
	return nil
}
