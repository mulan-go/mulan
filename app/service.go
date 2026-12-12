package mulan

import (
	"context"
	"errors"
	"reflect"

	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
)

func (app *App) Serve() error {
	results := app.startServices()
	for range app.srvs {
		if err := <-results; err != nil {
			return errors.Join(err, app.Close())
		}
	}
	return nil
}

func (app *App) startServices() <-chan error {
	results := make(chan error, len(app.srvs))
	for _, srv := range app.srvs {
		if app.debug > 0 {
			app.log.Debug("Serving service", zap.String("name", reflect.TypeOf(srv).String()))
		}
		go func() { results <- srv.Serve() }()
	}
	return results
}

func (app *App) Close() error {
	wg := errgroup.Group{}
	for _, srv := range app.srvs {
		if app.debug > 0 {
			app.log.Debug("Closing service", zap.String("name", reflect.TypeOf(srv).String()))
		}
		wg.Go(srv.Close)
	}
	return wg.Wait()
}

func (app *App) Shutdown(ctx context.Context) error {
	wg := errgroup.Group{}
	for _, srv := range app.srvs {
		if app.debug > 0 {
			app.log.Debug("Shutting down service", zap.String("name", reflect.TypeOf(srv).String()))
		}
		wg.Go(func() error { return srv.Shutdown(ctx) })
	}
	return wg.Wait()
}
