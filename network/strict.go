package network

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"reflect"
	"strings"
)

// decodeStrict reads JSON that came from outside into v, so that no two
// readers can take one document two ways. json v2 refuses a name given
// twice in one object and matches names exactly. On top of that, a
// member whose name differs from a field's only in case is refused,
// where json v2 would pass it by as unknown.
func decodeStrict(data []byte, v any) error {
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	if err := foldCheck(jsontext.Value(data), reflect.TypeOf(v)); err != nil {
		return fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	return nil
}

var rawType = reflect.TypeFor[jsontext.Value]()

// foldCheck walks raw beside the Go type it was read into, and refuses
// an object member named as a field of that type in another case.
func foldCheck(raw jsontext.Value, t reflect.Type) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch {
	case t == rawType, t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8:
		// Raw JSON or bytes: nothing of ours inside.
		return nil
	case t.Kind() == reflect.Struct && raw.Kind() == '{':
		fields := jsonFields(t)
		return eachMember(raw, func(name string, v jsontext.Value) error {
			if ft, ok := fields[name]; ok {
				return foldCheck(v, ft)
			}
			for known := range fields {
				if strings.EqualFold(known, name) {
					return fmt.Errorf("the member %q differs from %q only in case", name, known)
				}
			}
			return nil
		})
	case t.Kind() == reflect.Map && raw.Kind() == '{':
		if k := t.Elem().Kind(); k == reflect.Uint64 || k == reflect.String {
			// Nothing in it has members: a head names thousands of records.
			return nil
		}
		return eachMember(raw, func(_ string, v jsontext.Value) error { return foldCheck(v, t.Elem()) })
	case (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) && raw.Kind() == '[':
		d := jsontext.NewDecoder(bytes.NewReader(raw))
		if _, err := d.ReadToken(); err != nil {
			return err
		}
		for d.PeekKind() != ']' {
			v, err := d.ReadValue()
			if err != nil {
				return err
			}
			if err := foldCheck(v, t.Elem()); err != nil {
				return err
			}
		}
	}
	return nil
}

// eachMember calls fn for each member of a JSON object.
func eachMember(raw jsontext.Value, fn func(string, jsontext.Value) error) error {
	d := jsontext.NewDecoder(bytes.NewReader(raw))
	if _, err := d.ReadToken(); err != nil {
		return err
	}
	for d.PeekKind() != '}' {
		tok, err := d.ReadToken()
		if err != nil {
			return err
		}
		// A token holds only until the next read.
		name := tok.String()
		v, err := d.ReadValue()
		if err != nil {
			return err
		}
		if err := fn(name, v); err != nil {
			return err
		}
	}
	return nil
}

// jsonFields maps the JSON names of a struct's fields to their types,
// leaving out the fallback that keeps unknown members.
func jsonFields(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for f := range t.Fields() {
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if f.Anonymous || strings.Contains(","+opts+",", ",embed,") {
			continue
		}
		if name == "" {
			name = f.Name
		}
		out[name] = f.Type
	}
	return out
}
