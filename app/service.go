package mulan

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"github.com/mulan-go/mulan/app/service"
)

type serviceGroup struct {
	services []service.Servicer
	timeout  time.Duration
	active   atomic.Pointer[serviceRun]
}

// Each run owns its channels. Late Serve returns cannot block a goroutine or
// deliver an error to a subsequent run.
type serviceRun struct {
	log      *zap.Logger
	results  chan error
	stopped  chan struct{}
	stopping atomic.Bool
	stopErr  error
	closeAll func() error
}

func (app *App) AddService(srvs ...service.Servicer) *App {
	app.lifecycle.services = append(app.lifecycle.services, srvs...)
	return app
}

// Serve starts the registered services without running the CLI or loading config.
// It returns when all Serve calls finish or a service fails.
func (app *App) Serve() error {
	return app.ServeContext(context.Background())
}

// ServeContext is like Serve and gracefully shuts down on cancellation.
func (app *App) ServeContext(ctx context.Context) error {
	return app.lifecycle.serve(ctx, nil, nil)
}

// Close immediately stops all services. It may also interrupt a pending Shutdown.
func (app *App) Close() error {
	return app.lifecycle.close()
}

// Shutdown asks all services to stop gracefully and releases the active runner.
func (app *App) Shutdown(ctx context.Context) error {
	return app.lifecycle.shutdown(ctx)
}

func (g *serviceGroup) start(log *zap.Logger) (*serviceRun, error) {
	run := &serviceRun{
		log:     log,
		results: make(chan error, len(g.services)),
		stopped: make(chan struct{}),
		closeAll: sync.OnceValue(func() error {
			return g.stopServices("Closing service", service.Servicer.Close)
		}),
	}
	if !g.active.CompareAndSwap(nil, run) {
		return nil, ErrAlreadyRunning
	}
	for _, srv := range g.services {
		run.trace("Serving service", srv)
		go func() { run.results <- srv.Serve() }()
	}
	return run, nil
}

func (run *serviceRun) trace(message string, srv service.Servicer) {
	if run != nil && run.log != nil {
		run.log.Debug(message, zap.String("name", reflect.TypeOf(srv).String()))
	}
}

// A service can finish before its Shutdown hook returns. Only the caller
// that started the stop operation publishes its result.
func (run *serviceRun) finish(err error) error {
	run.stopErr = err
	close(run.stopped)
	return err
}

func (run *serviceRun) waitForStop() error {
	<-run.stopped
	return run.stopErr
}

func (run *serviceRun) fail(err error) error {
	if run.stopping.CompareAndSwap(false, true) {
		return errors.Join(err, run.finish(run.closeAll()))
	}
	// A failure during graceful shutdown must not force a second stop.
	return errors.Join(err, run.waitForStop())
}

func (g *serviceGroup) close() error {
	run := g.active.Load()
	if run == nil {
		return g.stopServices("Closing service", service.Servicer.Close)
	}
	if run.stopping.CompareAndSwap(false, true) {
		return run.finish(run.closeAll())
	}
	return run.closeAll()
}

func (g *serviceGroup) shutdown(ctx context.Context) error {
	run := g.active.Load()
	if run != nil && !run.stopping.CompareAndSwap(false, true) {
		select {
		case <-run.stopped:
			return run.stopErr
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	err := g.stopServices("Shutting down service", func(srv service.Servicer) error {
		return srv.Shutdown(ctx)
	})
	if run != nil {
		return run.finish(err)
	}
	return err
}

func (g *serviceGroup) shutdownGracefully(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), g.timeout)
	defer cancel()
	return g.shutdown(ctx)
}

func (g *serviceGroup) stopServices(message string, stop func(service.Servicer) error) error {
	var wg sync.WaitGroup
	// Preserve all errors in registration order, regardless of completion order.
	errs := make([]error, len(g.services))
	run := g.active.Load()
	for i, srv := range g.services {
		run.trace(message, srv)
		wg.Go(func() { errs[i] = stop(srv) })
	}
	wg.Wait()
	errs = slices.DeleteFunc(errs, func(err error) bool { return err == nil })
	if len(errs) == 1 {
		return errs[0]
	}
	return errors.Join(errs...)
}
