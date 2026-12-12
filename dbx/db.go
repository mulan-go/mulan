package dbx

import (
	"maps"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	gLogger "gorm.io/gorm/logger"
	zapgorm2 "moul.io/zapgorm2"
)

func NewLogger(isDebug bool) gLogger.Interface {
	logger := zapgorm2.New(zap.L())
	logger.IgnoreRecordNotFoundError = true
	if isDebug {
		return logger.LogMode(gLogger.Info)
	}
	return logger
}

func DefaultConfig() *gorm.Config {
	return &gorm.Config{
		QueryFields:                              true,
		DisableForeignKeyConstraintWhenMigrating: true,
		IgnoreRelationshipsWhenMigrating:         true,
	}
}

func New(dialector gorm.Dialector, cfg *Config,
	opts ...gorm.Option) (*gorm.DB, error) {
	// GORM runs AfterInitialize on every option. Passing both a default
	// and a custom Config makes it initialize the same plugins twice.
	config := DefaultConfig()
	options := make([]gorm.Option, 1, len(opts)+1)
	for _, opt := range opts {
		if custom, ok := opt.(*gorm.Config); ok {
			if custom != nil {
				*config = *custom
				config.ClauseBuilders = maps.Clone(custom.ClauseBuilders)
				config.Plugins = maps.Clone(custom.Plugins)
			}
			continue
		}
		options = append(options, opt)
	}
	options[0] = config
	db, err := gorm.Open(dialector, options...)
	if err != nil {
		// A plugin can fail after GORM successfully opened the pool.
		if db != nil && ownsPool(dialector) {
			if pool, poolErr := db.DB(); poolErr == nil {
				_ = pool.Close()
			}
		}
		zap.L().Error("Failed to open db", zap.Error(err))
		return nil, err
	}
	var conn *ConnConfig
	if cfg != nil {
		conn = cfg.Conn
	}
	conn = sqlitePool(dialector, conn)
	if conn != nil {
		sqlDB, err := db.DB()
		if err != nil {
			zap.L().Warn("Failed to get sql.db", zap.Error(err))
		} else {
			sqlDB.SetMaxIdleConns(conn.Idle)
			sqlDB.SetMaxOpenConns(conn.Open)
			sqlDB.SetConnMaxLifetime(time.Duration(conn.Lifetime) * time.Second)
		}
	}
	if cfg != nil && cfg.Debug {
		db = db.Debug()
	}
	return db, nil
}
