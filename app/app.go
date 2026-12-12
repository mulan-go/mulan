// Package mulan composes configuration, a Cobra command and application services.
package mulan

import (
	"context"
	"errors"
	"time"

	"github.com/joho/godotenv"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

type PreInitFunc func(context.Context) error

type Meta struct {
	ID          string
	Name        string
	CNName      string
	Description string
	Version     string
	Commit      string
	BuildAt     string
}

// Options supplies application-local dependencies. The zero value uses a
// private Viper, a no-op logger and a ten-second graceful shutdown timeout.
type Options struct {
	Viper           *viper.Viper
	Logger          *zap.Logger
	ShutdownTimeout time.Duration
}

// ErrAlreadyRunning indicates an overlapping command or service run on one App.
var ErrAlreadyRunning = errors.New("mulan: application already running")

// App is configured before execution. Use Close or Shutdown to stop a running app.
type App struct {
	*Meta
	config    configuration
	lifecycle serviceGroup
	log       *zap.Logger
	preInit   PreInitFunc
	cli       commandLine
}

// New loads .env and uses the process Viper for compatibility with vault.Inject.
// It inherits the current Zap logger without replacing it.
func New(meta *Meta, cfg any) *App {
	_ = godotenv.Load()
	return NewWithOptions(meta, cfg, Options{Viper: viper.GetViper(), Logger: zap.L()})
}

// NewWithOptions constructs an App without loading .env or modifying process
// globals. Give each concurrent App its own configuration, flags and Viper.
func NewWithOptions(meta *Meta, cfg any, opts Options) *App {
	if meta == nil {
		meta = &Meta{}
	}
	if opts.Viper == nil {
		opts.Viper = viper.New()
	}
	if opts.Logger == nil {
		opts.Logger = zap.NewNop()
	}
	if opts.ShutdownTimeout <= 0 {
		opts.ShutdownTimeout = 10 * time.Second
	}
	app := &App{
		Meta:      meta,
		log:       opts.Logger,
		config:    configuration{source: opts.Viper, target: cfg},
		lifecycle: serviceGroup{timeout: opts.ShutdownTimeout},
	}
	app.cli.init(meta, app.runRoot)
	app.SetVersionCmd(nil)
	return app
}

func (app *App) SetPreInit(f PreInitFunc) *App { app.preInit = f; return app }
func (app *App) Conf() any                     { return app.config.target }

func (app *App) SetLogger(log *zap.Logger) *App {
	if log == nil {
		log = zap.NewNop()
	}
	app.log = log
	return app
}
