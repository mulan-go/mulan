package req

import (
	"reflect"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	v "github.com/go-playground/validator/v10"
)

type defaultValidator struct{ validate *v.Validate }

func init() {
	validate := v.New()
	validate.SetTagName("binding")
	binding.Validator = &defaultValidator{validate: validate}
}

func (v *defaultValidator) Engine() any { return v.validate }

func (v *defaultValidator) ValidateStruct(obj any) error {
	if obj == nil {
		return nil
	}
	value := reflect.ValueOf(obj)
	switch value.Kind() {
	case reflect.Pointer:
		if value.IsNil() {
			return nil
		}
		return v.ValidateStruct(value.Elem().Interface())
	case reflect.Slice, reflect.Array:
		validateRet := make(binding.SliceValidationError, 0)
		for i := range value.Len() {
			if err := v.ValidateStruct(value.Index(i).Interface()); err != nil {
				validateRet = append(validateRet, err)
			}
		}
		if len(validateRet) == 0 {
			return nil
		}
		return validateRet
	case reflect.Struct:
		return v.validate.Struct(obj)
	default:
		return nil
	}
}

// Bind reports decoding errors immediately and validates the combined input.
func Bind(c *gin.Context, obj any) error {
	if err := bind(c, obj, true); err != nil {
		return c.Error(err)
	}
	return nil
}

// ShouldBind 忽略单个来源的绑定错误，应用默认值后校验最终结果。
func ShouldBind(c *gin.Context, obj any) error {
	return bind(c, obj, false)
}

func bind(c *gin.Context, obj any, strict bool) error {
	if len(c.Params) > 0 {
		params := make(map[string][]string, len(c.Params))
		for _, p := range c.Params {
			params[p.Key] = []string{p.Value}
		}
		if err := binding.MapFormWithTag(obj, params, "uri"); strict && err != nil {
			return err
		}
	}
	// Gin body decoders also validate. Only defer validation failures, never
	// syntax or conversion errors from decoding the body.
	if err := binding.Default(c.Request.Method, c.ContentType()).Bind(c.Request, obj); strict && err != nil {
		switch err.(type) {
		case v.ValidationErrors, binding.SliceValidationError:
		default:
			return err
		}
	}
	if err := binding.MapFormWithTag(obj, c.Request.URL.Query(), "form"); strict && err != nil {
		return err
	}
	if err := ApplyDefaults(obj); err != nil {
		return err
	}
	return binding.Validator.ValidateStruct(obj)
}
