package dbx

import (
	"net/url"
	"path/filepath"
	"strings"

	"github.com/spf13/pflag"
)

func FlagSet(name string) *pflag.FlagSet {
	fs := pflag.NewFlagSet(name, pflag.ContinueOnError)
	fs.Bool(name+".debug", false, "Database Debug Mode")
	fs.String(name+".dsn", "", "Database DSN")
	fs.String(name+".user", "", "Database User")
	fs.String(name+".pass", "", "Database Password")
	fs.String(name+".name", "", "Database Name")
	fs.Int(name+".conn.idle", 20, "Database MaxIdleConns")
	fs.Int(name+".conn.open", 250, "Database MaxOpenConns")
	fs.Int(name+".conn.lifetime", 3600, "Database ConnMaxLifetime")
	fs.Bool(name+".migrate", false, "Database Auto Migrate")
	return fs
}

type (
	ConnConfig struct {
		Idle     int `json:"idle" yaml:"idle"`
		Open     int `json:"open" yaml:"open"`
		Lifetime int `json:"lifetime" yaml:"lifetime"`
	}
	Config struct {
		sourceDSN string
		parsedDSN string
		scheme    string `json:"-" yaml:"-"`

		Conn    *ConnConfig       `json:"conn" yaml:"conn"`
		Args    map[string]string `json:"args" yaml:"args"`
		DSN     string            `json:"dsn" yaml:"dsn"`
		User    string            `json:"user" yaml:"user"`
		Pass    string            `json:"pass" yaml:"pass"`
		Name    string            `json:"name" yaml:"name"`
		Debug   bool              `json:"debug" yaml:"debug"`
		Migrate bool              `json:"migrate" yaml:"migrate"`
	}
)

func (c *Config) FlagSet(name string) *pflag.FlagSet { return FlagSet(name) }

func (c *Config) WithArgs(k, v string) *Config {
	if c.Args == nil {
		c.Args = make(map[string]string)
	}
	c.Args[k] = v
	return c
}

func (c *Config) Parse() *Config {
	return c.parse(false)
}

func (c *Config) parse(sqliteURI bool) *Config {
	// Keep the input URL so Parse can be called again after changing overrides.
	if c.DSN != c.parsedDSN {
		c.sourceDSN = c.DSN
	}
	c.scheme = ""
	source := c.sourceDSN
	scheme, path, ok := strings.Cut(source, "://")
	if ok && (scheme == "sqlite3" || scheme == "sqlite") {
		// SQLite's :memory: is not a valid URL host.
		name, query, _ := strings.Cut(path, "?")
		name, err := url.PathUnescape(name)
		if err != nil || name == "" {
			return c
		}
		c.scheme = scheme
		c.DSN = filepath.FromSlash(name)
		q := c.query(query)
		// The SQLite driver strips query parameters from plain filenames.
		// Use a file URI in Auto, keeping Parse's public path format intact.
		if sqliteURI && name != ":memory:" && (q != "" || strings.ContainsAny(name, "?#%")) {
			path := strings.TrimPrefix(filepath.ToSlash(name), "file:")
			c.DSN = "file:" + (&url.URL{Path: path}).EscapedPath()
		}
		if q != "" {
			c.DSN += "?" + q
		}
		c.parsedDSN = c.DSN
		return c
	}

	u, err := url.Parse(source)
	if err != nil {
		return c
	}
	c.scheme = u.Scheme
	user := u.User.Username()
	pass, _ := u.User.Password()
	if c.User != "" {
		user = c.User
	}
	if c.Pass != "" {
		pass = c.Pass
	}
	if c.Name != "" {
		u.Path = "/" + c.Name
	}
	u.RawQuery = c.query(u.RawQuery)
	if u.Scheme == "mysql" {
		// The MySQL driver expects raw credentials and an escaped database name.
		host := u.Host
		if !strings.HasPrefix(host, "tcp(") && !strings.HasPrefix(host, "unix(") {
			host = "tcp(" + host + ")"
		}
		c.DSN = host + "/" + url.PathEscape(strings.TrimPrefix(u.Path, "/"))
		if user != "" || pass != "" {
			c.DSN = user + ":" + pass + "@" + c.DSN
		}
		if u.RawQuery != "" {
			c.DSN += "?" + u.RawQuery
		}
	} else {
		if user != "" || pass != "" {
			u.User = url.UserPassword(user, pass)
		}
		c.DSN = u.String()
	}
	c.parsedDSN = c.DSN
	return c
}

func (c *Config) query(raw string) string {
	if len(c.Args) == 0 {
		return raw
	}
	query, _ := url.ParseQuery(raw)
	for k, v := range c.Args {
		query.Set(k, v)
	}
	return query.Encode()
}

func (c *Config) String() string { return c.DSN }
func (c *Config) R() *Config     { return c }
