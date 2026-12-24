package contracts

import (
	"encoding/json"
	"reflect"
	"strings"
)

var marshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()

// normalizeCollections returns a copy of value in which every nil slice or map that would go on the wire
// becomes empty, so a required collection is written as [] or {} and never as null (zero-value rule).
// A nil field tagged omitempty stays nil, so it is still left out. Types with their own MarshalJSON and
// structs with unexported fields (time.Time) are copied unchanged. A nil value stays nil.
func normalizeCollections(value interface{}) interface{} {
	if value == nil {
		return nil
	}
	return normalizeValue(reflect.ValueOf(value)).Interface()
}

func normalizeValue(v reflect.Value) reflect.Value {
	t := v.Type()
	if t.Implements(marshalerType) || reflect.PointerTo(t).Implements(marshalerType) {
		return v
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		out := reflect.New(t).Elem()
		out.Set(normalizeValue(v.Elem()))
		return out
	case reflect.Ptr:
		if v.IsNil() {
			return v
		}
		out := reflect.New(t.Elem())
		out.Elem().Set(normalizeValue(v.Elem()))
		return out
	case reflect.Struct:
		return normalizeStruct(v)
	case reflect.Slice:
		if v.IsNil() {
			return reflect.MakeSlice(t, 0, 0)
		}
		out := reflect.MakeSlice(t, v.Len(), v.Len())
		for i := 0; i < v.Len(); i++ {
			out.Index(i).Set(normalizeValue(v.Index(i)))
		}
		return out
	case reflect.Map:
		out := reflect.MakeMapWithSize(t, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			out.SetMapIndex(iter.Key(), normalizeValue(iter.Value()))
		}
		return out
	default:
		return v
	}
}

func normalizeStruct(v reflect.Value) reflect.Value {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		if t.Field(i).PkgPath != "" {
			return v
		}
	}
	out := reflect.New(t).Elem()
	for i := 0; i < t.NumField(); i++ {
		field := v.Field(i)
		tag := t.Field(i).Tag.Get("json")
		if tag == "-" || (strings.Contains(tag, ",omitempty") && isNil(field)) {
			out.Field(i).Set(field)
			continue
		}
		out.Field(i).Set(normalizeValue(field))
	}
	return out
}

func isNil(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr, reflect.Slice, reflect.Map:
		return v.IsNil()
	default:
		return false
	}
}
