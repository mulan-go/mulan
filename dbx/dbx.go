package dbx

import (
	"errors"
	"net/url"
	"strings"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func Auto(cfg *Config) (*gorm.DB, error) {
	if cfg == nil {
		return nil, errors.New("missing database config")
	}
	local := *cfg
	cfg = local.parse(true)
	gormCfg := DefaultConfig()
	gormCfg.Logger = NewLogger(cfg.Debug)
	var dialector gorm.Dialector
	switch cfg.scheme {
	case "mysql":
		dialector = mysql.New(mysql.Config{
			DSN:                    cfg.String(),
			DefaultStringSize:      255,
			DontSupportRenameIndex: true,
		})
	case "postgres":
		dialector = postgres.New(postgres.Config{
			DSN:                  cfg.String(),
			PreferSimpleProtocol: true,
		})
	case "sqlite", "sqlite3":
		dialector = sqlite.Open(cfg.String())
	default:
		return nil, errors.New("unsupported scheme: " + cfg.scheme)
	}
	return New(dialector, cfg, gormCfg)
}

// A private in-memory database exists only for the life of one connection.
// In shared mode it survives while at least one connection remains open.
func sqlitePool(dialector gorm.Dialector, conn *ConnConfig) *ConnConfig {
	d, ok := dialector.(*sqlite.Dialector)
	if !ok || d.Conn != nil {
		return conn
	}
	name, raw, _ := strings.Cut(d.DSN, "?")
	if name == ":memory:" {
		return &ConnConfig{Open: 1, Idle: 1}
	}
	if !strings.HasPrefix(name, "file:") {
		return conn
	}
	query, _ := url.ParseQuery(raw)
	if name != "file::memory:" && query.Get("mode") != "memory" {
		return conn
	}
	if query.Get("cache") != "shared" {
		return &ConnConfig{Open: 1, Idle: 1}
	}
	if conn != nil {
		return &ConnConfig{Open: conn.Open, Idle: max(1, conn.Idle)}
	}
	return nil
}

func ownsPool(dialector gorm.Dialector) bool {
	switch d := dialector.(type) {
	case *sqlite.Dialector:
		return d.Conn == nil
	case *mysql.Dialector:
		return d.Conn == nil
	case *postgres.Dialector:
		return d.Conn == nil
	default:
		return false
	}
}
