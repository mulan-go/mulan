package req

import (
	"errors"
	"net/http"
	"net/url"
	"reflect"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/gin-gonic/gin/codec/json"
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
	target := reflect.ValueOf(obj)
	if (target.Kind() != reflect.Pointer && target.Kind() != reflect.Map) || target.IsNil() {
		return errors.New("req: expected a non-nil pointer or map")
	}
	if len(c.Params) > 0 {
		params := make(map[string][]string, len(c.Params))
		for _, p := range c.Params {
			params[p.Key] = []string{p.Value}
		}
		if err := mapForm(obj, params, "uri"); strict && err != nil {
			return err
		}
	}
	if err := bindRequest(c.Request, c.ContentType(), obj, strict); err != nil {
		return err
	}
	if err := ApplyDefaults(obj); err != nil {
		return err
	}
	if binding.Validator == nil {
		return nil
	}
	return binding.Validator.ValidateStruct(obj)
}

// Gin writes map entries directly. A JSON null can also reset an initialized
// map before the query parameters are applied.
func mapForm(obj any, values url.Values, tag string) error {
	if len(values) > 0 {
		switch dst := obj.(type) {
		case *map[string]string:
			if *dst == nil {
				*dst = make(map[string]string, len(values))
			}
		case *map[string][]string:
			if *dst == nil {
				*dst = make(map[string][]string, len(values))
			}
		}
	}
	return binding.MapFormWithTag(obj, values, tag)
}

// Decode the common formats without invoking Gin's validator on a partially
// populated object. Leave custom binders and multipart file handling to Gin.
var (
	jsonBinderType = reflect.TypeOf(binding.JSON)
	formBinderType = reflect.TypeOf(binding.Form)
)

func bindRequest(r *http.Request, contentType string, obj any, strict bool) error {
	binder := binding.Default(r.Method, contentType)
	switch reflect.TypeOf(binder) {
	case formBinderType:
		if contentType == binding.MIMEMultipartPOSTForm {
			break
		}
		if err := r.ParseForm(); err != nil && strict {
			return err
		}
		// Form already contains the query. Avoid decoding it twice on GET.
		if len(r.PostForm) == 0 || r.URL.RawQuery == "" {
			err := mapForm(obj, r.Form, "form")
			if strict {
				return err
			}
			return nil
		}
		if err := mapForm(obj, r.PostForm, "form"); err != nil && strict {
			return err
		}
		return bindQuery(r, obj, strict)
	case jsonBinderType:
		if r.Body == nil {
			if strict {
				return errors.New("req: missing JSON body")
			}
		} else {
			decoder := json.API.NewDecoder(r.Body)
			if binding.EnableDecoderUseNumber {
				decoder.UseNumber()
			}
			if binding.EnableDecoderDisallowUnknownFields {
				decoder.DisallowUnknownFields()
			}
			if err := decoder.Decode(obj); err != nil && strict {
				return err
			}
		}
		return bindQuery(r, obj, strict)
	}
	if err := binder.Bind(r, obj); strict && err != nil {
		switch err.(type) {
		case v.ValidationErrors, binding.SliceValidationError:
		default:
			return err
		}
	}
	return bindQuery(r, obj, strict)
}

func bindQuery(r *http.Request, obj any, strict bool) error {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil && strict {
		return err
	}
	if len(query) == 0 && reflect.Indirect(reflect.ValueOf(obj)).Kind() == reflect.Map {
		return nil
	}
	if err := mapForm(obj, query, "form"); strict {
		return err
	}
	return nil
}
