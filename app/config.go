package mulan

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type configuration struct {
	source    *viper.Viper
	target    any
	bindFlags bool
}

// UnmarshalConfigOpt matches JSON names and accepts either '-' or '_' in keys.
func UnmarshalConfigOpt(dc *mapstructure.DecoderConfig) {
	dc.TagName = "json"
	dc.MatchName = func(key, field string) bool {
		return strings.EqualFold(strings.ReplaceAll(key, "-", "_"), strings.ReplaceAll(field, "-", "_"))
	}
}

func (app *App) UnmarshalConfig(cfg any) error {
	return app.config.source.Unmarshal(cfg, UnmarshalConfigOpt)
}

func (cfg *configuration) load(name string, flags *pflag.FlagSet) error {
	v := cfg.source
	v.SetEnvPrefix(name)
	v.SetEnvKeyReplacer(envKeyReplacer)
	v.AutomaticEnv()
	if name != "" {
		name += "_"
	}
	cfg.bindConfigEnv(reflect.TypeOf(cfg.target), name, "", nil)

	if err := cfg.bind(flags); err != nil {
		return err
	}
	path, err := flags.GetString("config")
	if err != nil {
		return err
	}
	if path != "" {
		v.SetConfigFile(path)
	} else {
		v.AddConfigPath(".")
		v.SetConfigName("config")
		v.SetConfigType("")
	}
	if err := v.ReadInConfig(); err != nil {
		var missing viper.ConfigFileNotFoundError
		if path != "" || !errors.As(err, &missing) {
			return err
		}
	}
	if cfg.target == nil {
		return nil
	}
	return v.Unmarshal(cfg.target, UnmarshalConfigOpt)
}

// Bind after parsing, when Cobra has merged persistent and local flags.
func (cfg *configuration) bind(flags *pflag.FlagSet) error {
	var err error
	flags.VisitAll(func(f *pflag.Flag) {
		if err != nil || f.Name == "help" {
			return
		}
		if !cfg.bindFlags && f.Name != "config" && f.Name != "debug" {
			return
		}
		err = cfg.source.BindPFlag(f.Name, f)
		// An exact JSON key wins over MatchName. Only an explicit flag
		// should also override the underscore spelling from a config file.
		if err == nil && f.Changed && strings.Contains(f.Name, "-") {
			err = cfg.source.BindPFlag(strings.ReplaceAll(f.Name, "-", "_"), f)
		}
	})
	return err
}

var envKeyReplacer = strings.NewReplacer(".", "_", "-", "_")

// AutomaticEnv looks up known keys but Unmarshal cannot discover fields
// supplied only through the environment. Walk types, not values, so nil
// sections and fields tagged omitempty work without allocating defaults.
func (cfg *configuration) bindConfigEnv(t reflect.Type, prefix, path string, parents []reflect.Type) {
	if t == nil {
		return
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || slices.Contains(parents, t) {
		return
	}
	parents = append(parents, t)
	for field := range t.Fields() {
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !field.IsExported() || name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		if strings.Contains(","+options+",", ",squash,") {
			cfg.bindConfigEnv(field.Type, prefix, path, parents)
			continue
		}
		key := path + name
		// Only bind leaves. A scalar env var named after a section cannot
		// populate the struct and would hide its individual settings.
		typ := field.Type
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		if typ.Kind() == reflect.Struct {
			cfg.bindConfigEnv(typ, prefix, key+".", parents)
			continue
		}
		env := envKeyReplacer.Replace(strings.ToUpper(prefix + key))
		if os.Getenv(env) != "" {
			cfg.source.MustBindEnv(key)
		}
	}
}
