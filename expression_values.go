package mybatisxml

import (
	"fmt"
	"math"
	"math/big"
	"reflect"
	"strings"
	"unicode/utf16"
)

func exactNumber(v any) (*big.Rat, bool) {
	r := new(big.Rat)
	switch n := v.(type) {
	case *big.Int:
		if n == nil {
			return nil, false
		}
		return r.SetInt(n), true
	case *big.Rat:
		if n == nil {
			return nil, false
		}
		return r.Set(n), true
	}
	x := reflect.ValueOf(v)
	switch x.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return r.SetInt64(x.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return r.SetUint64(x.Uint()), true
	case reflect.Float32, reflect.Float64:
		return r, r.SetFloat64(x.Float()) != nil
	}
	return nil, false
}
func compactInteger(n *big.Int) any {
	if n.IsInt64() {
		return n.Int64()
	}
	return n
}
func expressionString(v any) (string, error) {
	if nullValue(v) {
		return "", nil
	}
	switch x := v.(type) {
	case fmt.Stringer:
		return x.String(), nil
	}
	switch reflect.TypeOf(v).Kind() {
	case reflect.String, reflect.Bool:
		return fmt.Sprint(v), nil
	}
	if _, ok := exactNumber(v); ok {
		return fmt.Sprint(v), nil
	}
	return "", fmt.Errorf("cannot convert %T to text", v)
}
func equalValues(a, b any) bool {
	if nullValue(a) || nullValue(b) {
		return nullValue(a) && nullValue(b)
	}
	x, ok := exactNumber(a)
	y, ok2 := exactNumber(b)
	if ok && ok2 {
		return x.Cmp(y) == 0
	}
	return reflect.DeepEqual(a, b)
}
func applyBinary(op string, left, right any) (any, error) {
	switch op {
	case "eq", "==":
		return equalValues(left, right), nil
	case "neq", "!=":
		return !equalValues(left, right), nil
	}
	a, isText := left.(string)
	b, isText2 := right.(string)
	if op == "+" && (isText || isText2) {
		l, e := expressionString(left)
		if e != nil {
			return nil, e
		}
		r, e := expressionString(right)
		return l + r, e
	}
	var cmp int
	if isText && isText2 {
		cmp = strings.Compare(a, b)
	} else {
		x, ok := exactNumber(left)
		y, ok2 := exactNumber(right)
		if !ok || !ok2 {
			return nil, fmt.Errorf("numeric operands required")
		}
		cmp = x.Cmp(y)
		switch op {
		case "+":
			x.Add(x, y)
		case "-":
			x.Sub(x, y)
		case "*":
			x.Mul(x, y)
		case "/", "%":
			if y.Sign() == 0 {
				return nil, fmt.Errorf("division by zero")
			}
			if op == "%" {
				if !x.IsInt() || !y.IsInt() {
					return nil, fmt.Errorf("integer operands required")
				}
				return compactInteger(new(big.Int).Rem(x.Num(), y.Num())), nil
			}
			if integerInput(left) && integerInput(right) {
				return compactInteger(new(big.Int).Quo(x.Num(), y.Num())), nil
			}
			x.Quo(x, y)
		}
		if strings.Contains("+-*/", op) {
			if x.IsInt() && integerInput(left) && integerInput(right) {
				return compactInteger(x.Num()), nil
			}
			return x, nil
		}
	}
	switch op {
	case "<", "lt":
		return cmp < 0, nil
	case "<=", "lte":
		return cmp <= 0, nil
	case ">", "gt":
		return cmp > 0, nil
	case ">=", "gte":
		return cmp >= 0, nil
	}
	return nil, fmt.Errorf("unsupported operator %s", op)
}
func integerInput(v any) bool {
	switch v.(type) {
	case *big.Rat:
		return false
	}
	k := reflect.ValueOf(v).Kind()
	return k != reflect.Float32 && k != reflect.Float64
}

// 参数个数与接收者类型分开检查，防止 XML 中的方法调用引发 Go 反射异常。
var methodArity = map[string][2]int{"size": {0, 0}, "isEmpty": {0, 0}, "length": {0, 0}, "get": {1, 1}, "getKey": {0, 0}, "getValue": {0, 0}, "contains": {1, 1}, "containsAll": {1, 1}, "containsKey": {1, 1}, "containsValue": {1, 1}, "keySet": {0, 0}, "values": {0, 0}, "entrySet": {0, 0}, "toString": {0, 0}, "trim": {0, 0}, "toLowerCase": {0, 0}, "toUpperCase": {0, 0}, "startsWith": {1, 2}, "endsWith": {1, 1}, "substring": {1, 2}, "charAt": {1, 1}, "indexOf": {1, 2}, "lastIndexOf": {1, 2}, "replace": {2, 2}}

func callMethod(receiver any, name string, args []any) (any, error) {
	a, ok := methodArity[name]
	if !ok || len(args) < a[0] || len(args) > a[1] {
		return nil, fmt.Errorf("invalid method or argument count: %s", name)
	}
	if nullValue(receiver) {
		return nil, fmt.Errorf("nil receiver for %s", name)
	}
	if name == "toString" {
		return expressionString(receiver)
	}
	if e, ok := receiver.(mapEntry); ok {
		switch name {
		case "getKey":
			return e.key, nil
		case "getValue":
			return e.value, nil
		}
	}
	v := reflect.Indirect(reflect.ValueOf(receiver))
	switch v.Kind() {
	case reflect.String:
		return stringMethod(v.String(), name, args)
	case reflect.Map, reflect.Array, reflect.Slice:
		switch name {
		case "size", "length":
			return v.Len(), nil
		case "isEmpty":
			return v.Len() == 0, nil
		case "get":
			return resolveIndex(receiver, args[0])
		}
		if v.Kind() == reflect.Map {
			if v.Type().Key().Kind() != reflect.String {
				return nil, ErrUnsupported
			}
			switch name {
			case "containsKey":
				k, ok := args[0].(string)
				return ok && v.MapIndex(reflect.ValueOf(k).Convert(v.Type().Key())).IsValid(), nil
			case "entrySet":
				return mapEntries(v.Interface()), nil
			case "values", "keySet", "containsValue":
				out := []any{}
				for _, e := range mapEntries(v.Interface()) {
					if name == "containsValue" && equalValues(e.value, args[0]) {
						return true, nil
					}
					if name == "keySet" {
						out = append(out, e.key)
					} else {
						out = append(out, e.value)
					}
				}
				if name == "containsValue" {
					return false, nil
				}
				return out, nil
			}
		} else {
			contains := func(w any) bool {
				for i := 0; i < v.Len(); i++ {
					if equalValues(v.Index(i).Interface(), w) {
						return true
					}
				}
				return false
			}
			switch name {
			case "contains":
				return contains(args[0]), nil
			case "containsAll":
				items := reflect.ValueOf(args[0])
				if items.Kind() != reflect.Slice && items.Kind() != reflect.Array {
					break
				}
				for i := 0; i < items.Len(); i++ {
					if !contains(items.Index(i).Interface()) {
						return false, nil
					}
				}
				return true, nil
			}
		}
	}
	return nil, fmt.Errorf("invalid receiver %T for %s", receiver, name)
}
func indexValue(v any) (int, error) {
	n, ok := exactNumber(v)
	if !ok || !n.IsInt() || !n.Num().IsInt64() || n.Num().Int64() > math.MaxInt {
		return 0, fmt.Errorf("integer index required")
	}
	return int(n.Num().Int64()), nil
}
func stringMethod(s, name string, args []any) (any, error) {
	units := utf16.Encode([]rune(s))
	switch name {
	case "size", "length":
		return len(units), nil
	case "isEmpty":
		return len(s) == 0, nil
	case "trim":
		return strings.TrimFunc(s, func(r rune) bool { return r <= 32 }), nil
	case "toLowerCase":
		return strings.ToLower(s), nil
	case "toUpperCase":
		return strings.ToUpper(s), nil
	case "substring", "charAt":
		start, err := indexValue(args[0])
		if err != nil {
			return nil, err
		}
		end := len(units)
		if name == "charAt" {
			end = start + 1
		} else if len(args) == 2 {
			end, err = indexValue(args[1])
		}
		if err != nil || start < 0 || end < start || end > len(units) {
			return nil, fmt.Errorf("invalid string range")
		}
		u := units[start:end]
		if len(u) > 0 && ((u[0] >= 0xdc00 && u[0] <= 0xdfff) || (u[len(u)-1] >= 0xd800 && u[len(u)-1] <= 0xdbff)) {
			return nil, fmt.Errorf("isolated UTF-16 surrogate")
		}
		return string(utf16.Decode(u)), nil
	}
	if len(args) == 0 {
		return nil, fmt.Errorf("unknown string method")
	}
	needle, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("string argument required")
	}
	switch name {
	case "endsWith":
		return strings.HasSuffix(s, needle), nil
	case "contains":
		return strings.Contains(s, needle), nil
	case "replace":
		repl, ok := args[1].(string)
		if !ok {
			return nil, fmt.Errorf("string replacement required")
		}
		return strings.ReplaceAll(s, needle, repl), nil
	}
	if name != "startsWith" && name != "indexOf" && name != "lastIndexOf" {
		return nil, fmt.Errorf("invalid string method %s", name)
	}
	n := utf16.Encode([]rune(needle))
	from := 0
	if name == "lastIndexOf" {
		from = len(units)
	}
	if len(args) == 2 {
		var err error
		from, err = indexValue(args[1])
		if err != nil {
			return nil, err
		}
	}
	for i := 0; i <= len(units)-len(n); i++ {
		p := i
		if name == "lastIndexOf" {
			p = len(units) - len(n) - i
			if p > from {
				continue
			}
		} else if p < from {
			continue
		}
		if name == "startsWith" && p != from {
			continue
		}
		if reflect.DeepEqual(units[p:p+len(n)], n) || len(n) == 0 {
			if name == "startsWith" {
				return true, nil
			}
			return p, nil
		}
	}
	if name == "startsWith" {
		return false, nil
	}
	return -1, nil
}
