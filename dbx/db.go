package dbx

import (
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	gLogger "gorm.io/gorm/logger"
	zapgorm2 "moul.io/zapgorm2"
)

// NewLogger creates a zap-backed GORM logger.
//
// The logger always ignores ErrRecordNotFound. When trace is true, SQL trace
// logging is enabled (LogLevel Info); otherwise only warnings and errors are
// logged.
func NewLogger(trace bool) gLogger.Interface {
	logger := zapgorm2.New(zap.L())
	logger.IgnoreRecordNotFoundError = true
	if trace {
		logger = logger.LogMode(gLogger.Info).(zapgorm2.Logger)
	}
	logger.SetAsDefault()
	return logger
}

func DefaultConfig() *gorm.Config {
	return &gorm.Config{
		QueryFields:                              true,
		DisableForeignKeyConstraintWhenMigrating: true,
		IgnoreRelationshipsWhenMigrating:         true,
		// PrepareStmt:                              true,
	}
}

func New(dialector gorm.Dialector, cfg *Config,
	opts ...gorm.Option) (*gorm.DB, error) {
	logger := NewLogger(cfg.Trace)

	// Connection retry policy. Defaults to a single attempt with no retry.
	attempts := 1
	interval := time.Second
	if cfg.Conn != nil {
		if cfg.Conn.Retry > 0 {
			attempts += cfg.Conn.Retry
		}
		if cfg.Conn.RetryInterval > 0 {
			interval = cfg.Conn.RetryInterval
		}
	}

	var db *gorm.DB
	var err error
	for attempt := 0; attempt < attempts; attempt++ {
		config, cfgErr := buildConfig(logger, opts...)
		if cfgErr != nil {
			zap.L().Error("Failed to build gorm config", zap.Error(cfgErr))
			return nil, cfgErr
		}
		db, err = gorm.Open(dialector, config)
		if err == nil {
			break
		}
		if attempt+1 < attempts {
			zap.L().Warn("failed to connect to database, retrying",
				zap.String("name", dialector.Name()),
				zap.Int("attempt", attempt+1),
				zap.Int("max_attempts", attempts),
				zap.Duration("retry_interval", interval),
				zap.Error(err),
			)
			time.Sleep(interval)
		}
	}
	if err != nil {
		zap.L().Error("Failed to open db",
			zap.String("name", dialector.Name()),
			zap.Error(err),
		)
		return nil, err
	}

	// sql.DB Config
	if cfg.Conn != nil {
		sqlDB, err := db.DB()
		if err != nil {
			zap.L().Warn("Failed to get sql.db", zap.Error(err))
		} else {
			sqlDB.SetMaxIdleConns(cfg.Conn.Idle)                                     // 最大空闲连接
			sqlDB.SetMaxOpenConns(cfg.Conn.Open)                                     // 最大连接数
			sqlDB.SetConnMaxLifetime(time.Duration(cfg.Conn.Lifetime) * time.Second) // 最大可复用时间
		}
	}
	if cfg.Debug {
		db = db.Debug()
	}
	return db, nil
}

// buildConfig resolves the *gorm.Config used for a single connection attempt.
//
// A caller-supplied *gorm.Config takes full control over the GORM settings;
// otherwise the conservative defaults from DefaultConfig apply. The dbx logger
// is attached unless the caller provides their own logger.
func buildConfig(logger gLogger.Interface, opts ...gorm.Option) (*gorm.Config, error) {
	config := DefaultConfig()
	config.Logger = logger

	// If the caller supplied a *gorm.Config, it replaces the defaults. Copy it
	// so gorm.Open mutations do not leak back into the caller's config across
	// retry attempts.
	for _, opt := range opts {
		if c, ok := opt.(*gorm.Config); ok {
			cc := *c
			config = &cc
		}
	}
	if config.Logger == nil {
		config.Logger = logger
	}

	// Apply non-config options (e.g. plugins) on top of the resolved config.
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if _, ok := opt.(*gorm.Config); ok {
			continue
		}
		if err := opt.Apply(config); err != nil {
			return nil, err
		}
	}
	return config, nil
}
