package req

import (
	"fmt"
	"reflect"
	"strconv"
	"sync"
)

// Cache only immutable metadata and scalar values, never a request's pointers.
type defaultField struct {
	index int
	value reflect.Value
	err   error
}

var defaultsByType sync.Map // reflect.Type -> []defaultField

func defaultsFor(t reflect.Type) []defaultField {
	if cached, ok := defaultsByType.Load(t); ok {
		return cached.([]defaultField)
	}
	var fields []defaultField
	for i := range t.NumField() {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		typ := sf.Type
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		tag := sf.Tag.Get("default")
		if tag == "" {
			if typ.Kind() == reflect.Struct {
				fields = append(fields, defaultField{index: i})
			}
			continue
		}
		if sf.Type.Kind() == reflect.Pointer && typ.Kind() == reflect.Struct {
			continue
		}
		value := reflect.New(typ).Elem()
		err := setScalarDefault(value, tag)
		if err != nil {
			err = fmt.Errorf("%s: %w", sf.Name, err)
		}
		fields = append(fields, defaultField{index: i, value: value, err: err})
	}
	defaultsByType.Store(t, fields)
	return fields
}

// ApplyDefaults 根据结构体字段的 `default` tag 为零值字段填充默认值。
// 在 Bind / ShouldBind 中于校验前自动调用；也可在手动绑定后单独调用。
func ApplyDefaults(obj any) error {
	if obj == nil {
		return nil
	}
	return applyDefaults(reflect.ValueOf(obj), nil)
}

func applyDefaults(v reflect.Value, seen map[reflect.Value]bool) error {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct || !v.CanSet() {
		return nil
	}
	for _, plan := range defaultsFor(v.Type()) {
		field := v.Field(plan.index)
		if !plan.value.IsValid() {
			if field.Kind() == reflect.Pointer {
				if field.IsNil() || seen[field.Elem()] {
					continue
				}
				if seen == nil {
					seen = make(map[reflect.Value]bool)
				}
				seen[field.Elem()] = true
			}
			if err := applyDefaults(field, seen); err != nil {
				return err
			}
			continue
		}
		if field.Kind() == reflect.Pointer && !field.IsNil() {
			field = field.Elem()
		}
		if !field.IsZero() {
			continue
		}
		if plan.err != nil {
			return plan.err
		}
		if field.Kind() == reflect.Pointer {
			field.Set(reflect.New(field.Type().Elem()))
			field = field.Elem()
		}
		field.Set(plan.value)
	}
	return nil
}

func setScalarDefault(field reflect.Value, tag string) error {
	switch field.Kind() {
	case reflect.String:
		field.SetString(tag)
	case reflect.Bool:
		b, err := strconv.ParseBool(tag)
		if err != nil {
			return err
		}
		field.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(tag, 10, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(tag, 10, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetUint(n)
	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(tag, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetFloat(n)
	default:
		return fmt.Errorf("unsupported kind %s for default tag", field.Kind())
	}
	return nil
}
