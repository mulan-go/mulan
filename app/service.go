package mulan

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"

	"go.uber.org/zap"

	"github.com/mulan-go/mulan/app/service"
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
	return app.stopServices("Closing service", service.Servicer.Close)
}

func (app *App) Shutdown(ctx context.Context) error {
	return app.stopServices("Shutting down service", func(srv service.Servicer) error {
		return srv.Shutdown(ctx)
	})
}

func (app *App) stopServices(message string, stop func(service.Servicer) error) error {
	var wg sync.WaitGroup
	// Preserve all errors in registration order, regardless of completion order.
	errs := make([]error, len(app.srvs))
	for i, srv := range app.srvs {
		if app.debug > 0 {
			app.log.Debug(message, zap.String("name", reflect.TypeOf(srv).String()))
		}
		wg.Go(func() { errs[i] = stop(srv) })
	}
	wg.Wait()
	errs = slices.DeleteFunc(errs, func(err error) bool { return err == nil })
	if len(errs) == 1 {
		return errs[0]
	}
	return errors.Join(errs...)
}
