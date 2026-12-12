//go:build goexperiment.jsonv2

package rsp

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
)

// MarshalJSONTo streams the registry into the response encoder without
// allocating a second JSON document for the nested data field.
func (r ErrorRegistry) MarshalJSONTo(enc *jsontext.Encoder) error {
	lock.RLock()
	defer lock.RUnlock()
	return jsonv2.MarshalEncode(enc, map[int]*AppError(r))
}
