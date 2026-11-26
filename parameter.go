package mybatisxml

import (
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type mapEntry struct{ key, value any }

func newBindings(params []any) map[string]any {
	b := map[string]any{}
	switch len(params) {
	case 0:
		b["_parameter"] = nil
	case 1:
		value := params[0]
		if isStringMap(value) {
			b = mapValueBindings(value)
			b["_parameter"] = value
		} else if isSliceOrArray(value) {
			wrapped := collectionBindings(value)
			b = maps.Clone(wrapped)
			b["_parameter"] = wrapped
		} else {
			b["_parameter"] = value
		}
	default:
		for i, value := range params {
			b["param"+strconv.Itoa(i+1)] = value
			b[strconv.Itoa(i)] = value
		}
		b["_parameter"] = maps.Clone(b)
	}
	return b
}

func mapValueBindings(value any) map[string]any {
	result := map[string]any{}
	rv := reflect.ValueOf(value)
	for _, key := range rv.MapKeys() {
		result[key.String()] = rv.MapIndex(key).Interface()
	}
	return result
}
func isStringMap(value any) bool {
	if value == nil {
		return false
	}
	t := reflect.TypeOf(value)
	return t.Kind() == reflect.Map && t.Key().Kind() == reflect.String
}
func isSliceOrArray(value any) bool {
	if value == nil {
		return false
	}
	k := reflect.TypeOf(value).Kind()
	return k == reflect.Slice || k == reflect.Array
}
func collectionBindings(value any) map[string]any {
	result := map[string]any{}
	if reflect.TypeOf(value).Kind() == reflect.Slice {
		result["collection"] = value
		result["list"] = value
	} else {
		result["array"] = value
	}
	return result
}

// 按最浅的嵌入层选择别名。同层重名的字段在访问时报告歧义。
type fieldPath struct {
	path      []int
	ambiguous bool
}

var fieldCache sync.Map

func fieldsOf(t reflect.Type) map[string]fieldPath {
	if cached, ok := fieldCache.Load(t); ok {
		return cached.(map[string]fieldPath)
	}
	result := map[string]fieldPath{}
	var visit func(reflect.Type, []int, map[reflect.Type]bool)
	visit = func(t reflect.Type, prefix []int, seen map[reflect.Type]bool) {
		if seen[t] {
			return
		}
		seen[t] = true
		defer delete(seen, t)
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			path := append(slices.Clone(prefix), i)
			names := []string{f.Name}
			skip := false
			for _, tag := range []string{"db", "mybatis", "json"} {
				alias, _, _ := strings.Cut(f.Tag.Get(tag), ",")
				if alias == "-" {
					if tag != "json" {
						skip = true
					}
					continue
				}
				if alias != "" && !slices.Contains(names, alias) {
					names = append(names, alias)
				}
			}
			if skip {
				continue
			}
			for _, name := range names {
				prev, ok := result[name]
				if !ok || len(path) < len(prev.path) {
					result[name] = fieldPath{path: path}
				} else if len(prev.path) == len(path) {
					prev.ambiguous = true
					result[name] = prev
				}
			}
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if f.Anonymous && ft.Kind() == reflect.Struct {
				visit(ft, path, seen)
			}
		}
	}
	visit(t, nil, map[reflect.Type]bool{})
	v, _ := fieldCache.LoadOrStore(t, result)
	return v.(map[string]fieldPath)
}
func nullValue(value any) bool {
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Interface, reflect.Pointer, reflect.Slice, reflect.Map:
		return v.IsNil()
	}
	return false
}
func resolveProperty(value any, name string) (any, error) {
	if nullValue(value) {
		return nil, fmt.Errorf("%w: %s on nil", ErrMissingParameter, name)
	}
	if e, ok := value.(mapEntry); ok {
		switch name {
		case "key":
			return e.key, nil
		case "value":
			return e.value, nil
		}
	}
	rv := reflect.ValueOf(value)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, nil
		}
		rv = rv.Elem()
	}
	if rv.Kind() == reflect.Map {
		if rv.Type().Key().Kind() != reflect.String {
			return nil, ErrUnsupported
		}
		item := rv.MapIndex(reflect.ValueOf(name).Convert(rv.Type().Key()))
		if !item.IsValid() {
			return nil, nil
		}
		return item.Interface(), nil
	}
	if rv.Kind() != reflect.Struct {
		return nil, fmt.Errorf("property %s is not available on %T", name, value)
	}
	field, ok := fieldsOf(rv.Type())[name]
	if !ok || field.ambiguous {
		return nil, fmt.Errorf("%w: missing or ambiguous field %s on %s", ErrMissingParameter, name, rv.Type())
	}
	v, err := rv.FieldByIndexErr(field.path)
	if err != nil {
		return nil, err
	}
	return v.Interface(), nil
}

func resolveIndex(value any, key any) (any, error) {
	if nullValue(value) {
		return nil, ErrMissingParameter
	}
	rv := reflect.ValueOf(value)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, nil
		}
		rv = rv.Elem()
	}
	if rv.Kind() == reflect.Map {
		if rv.Type().Key().Kind() != reflect.String {
			return nil, ErrUnsupported
		}
		if i, ok := exactNumber(key); ok && i.IsInt() {
			key = i.Num().String()
		}
		if reflect.ValueOf(key).Kind() != reflect.String {
			return nil, fmt.Errorf("expected string map key")
		}
		item := rv.MapIndex(reflect.ValueOf(key).Convert(rv.Type().Key()))
		if !item.IsValid() {
			return nil, nil
		}
		return item.Interface(), nil
	}
	index, err := indexValue(key)
	if err != nil {
		return nil, err
	}
	if rv.Kind() == reflect.String {
		return stringMethod(rv.String(), "charAt", []any{index})
	}
	if rv.Kind() == reflect.Array || rv.Kind() == reflect.Slice {
		i := int(index)
		if i < 0 || i >= rv.Len() {
			return nil, fmt.Errorf("index out of range")
		}
		return rv.Index(i).Interface(), nil
	}
	return nil, fmt.Errorf("value is not indexable")
}

func mapEntries(value any) []mapEntry {
	rv := reflect.ValueOf(value)
	keys := rv.MapKeys()
	slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
	result := make([]mapEntry, 0, len(keys))
	for _, k := range keys {
		result = append(result, mapEntry{k.Interface(), rv.MapIndex(k).Interface()})
	}
	return result
}
func driverValue(value any) (any, error) {
	if value == nil {
		return nil, nil
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n := rv.Uint()
		if n > math.MaxInt64 {
			return nil, fmt.Errorf("unsigned integer exceeds int64")
		}
		return int64(n), nil
	case reflect.Float32, reflect.Float64:
		n := rv.Float()
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, fmt.Errorf("non-finite float")
		}
		return n, nil
	case reflect.Bool:
		return rv.Bool(), nil
	case reflect.String:
		return rv.String(), nil
	case reflect.Slice:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			if rv.IsNil() {
				return nil, nil
			}
			data := append([]byte{}, rv.Bytes()...)
			return data, nil
		}
	case reflect.Struct:
		if t, ok := value.(time.Time); ok {
			return t, nil
		}
	}
	return nil, fmt.Errorf("unsupported SQL value %T", value)
}
