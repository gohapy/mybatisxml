package mybatisxml

import (
	"database/sql/driver"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const handlerPrefix = "org.apache.ibatis.type."

var supportedHandlers = strings.Fields("String NString Character Byte Short Integer Long Float Double Boolean ByteArray BigDecimal BigInteger Object DateOnly SqlDate LocalDate TimeOnly SqlTime LocalTime SqlTimestamp Date LocalDateTime OffsetDateTime ZonedDateTime Instant")

func validateParameter(p Parameter) error {
	if p.Mode != "IN" && p.Mode != "OUT" && p.Mode != "INOUT" {
		return fmt.Errorf("invalid mode")
	}
	if p.JDBCType != "" && !wordIn("ARRAY BIT TINYINT SMALLINT INTEGER BIGINT FLOAT REAL DOUBLE NUMERIC DECIMAL CHAR VARCHAR LONGVARCHAR DATE TIME TIMESTAMP BINARY VARBINARY LONGVARBINARY NULL OTHER BLOB CLOB BOOLEAN CURSOR UNDEFINED NVARCHAR NCHAR NCLOB STRUCT JAVA_OBJECT DISTINCT REF DATALINK ROWID LONGNVARCHAR SQLXML DATETIMEOFFSET TIME_WITH_TIMEZONE TIMESTAMP_WITH_TIMEZONE", p.JDBCType) {
		return fmt.Errorf("unknown jdbcType %s", p.JDBCType)
	}
	if p.JavaType != "" {
		t := strings.TrimSuffix(strings.ToLower(p.JavaType), "[]")
		if !wordIn("string byte char character long short int integer double float boolean date decimal bigdecimal biginteger object map hashmap list arraylist collection iterator resultset", strings.TrimPrefix(t, "_")) && !wordIn("java.lang.String java.lang.Character java.util.Date java.util.Map java.util.List java.util.Collection java.util.Iterator java.util.HashMap java.util.ArrayList java.math.BigDecimal java.math.BigInteger java.sql.Date java.sql.Time java.sql.Timestamp", p.JavaType) {
			return fmt.Errorf("%w: javaType %s", ErrUnsupported, p.JavaType)
		}
	}
	if p.TypeHandler != "" {
		for _, h := range supportedHandlers {
			if p.TypeHandler == handlerPrefix+h+"TypeHandler" {
				return nil
			}
		}
		return fmt.Errorf("%w: typeHandler %s", ErrUnsupported, p.TypeHandler)
	}
	return nil
}
func wordIn(list, word string) bool {
	return word != "" && !strings.ContainsAny(word, " \t\n") && strings.Contains(" "+list+" ", " "+word+" ")
}
func convertParameter(p Parameter, v any) (any, error) {
	// nil 指针表示 SQL NULL，避免调用可能无法处理 nil 接收者的 Value 方法。
	if r := reflect.ValueOf(v); r.Kind() == reflect.Pointer && r.IsNil() {
		return nil, nil
	}
	// 与 database/sql 使用同样的 nil 接收者规则；先调用 Value，再将返回值交给指定处理器。
	if _, ok := v.(driver.Valuer); ok {
		converted, err := driver.DefaultParameterConverter.ConvertValue(v)
		if err != nil {
			return nil, err
		}
		v = converted
	} else if r := reflect.ValueOf(v); r.Kind() == reflect.Pointer && !r.IsNil() {
		// 保留精确数值的指针类型，其他指针以其指向的值参与绑定。
		switch v.(type) {
		case *big.Int, *big.Rat:
		default:
			return convertParameter(p, r.Elem().Interface())
		}
	}
	if nullValue(v) {
		return nil, nil
	}
	name := strings.TrimSuffix(strings.TrimPrefix(p.TypeHandler, handlerPrefix), "TypeHandler")
	if p.NumericScale != nil {
		if _, ok := exactNumber(v); !ok && name != "BigDecimal" && name != "BigInteger" {
			return nil, fmt.Errorf("numericScale requires a numeric value")
		}
	}
	switch name {
	case "String", "NString":
		return expressionString(v)
	case "Character":
		s, err := expressionString(v)
		if err != nil || utf8.RuneCountInString(s) != 1 {
			return nil, fmt.Errorf("expected one character")
		}
		return s, nil
	case "Byte", "Short", "Integer", "Long":
		n, ok := exactNumber(v)
		if ok && n.IsInt() && n.Num().IsInt64() {
			i := n.Num().Int64()
			bits := map[string]int{"Byte": 8, "Short": 16, "Integer": 32, "Long": 64}[name]
			if bits == 64 || (i >= -(1<<(bits-1)) && i < 1<<(bits-1)) {
				return i, nil
			}
		}
	case "Float", "Double":
		n, ok := exactNumber(v)
		if ok {
			f, _ := n.Float64()
			if name == "Float" {
				f = float64(float32(f))
			}
			if !math.IsInf(f, 0) {
				return f, nil
			}
		}
	case "Boolean":
		if reflect.ValueOf(v).Kind() == reflect.Bool {
			return reflect.ValueOf(v).Bool(), nil
		}
	case "ByteArray":
		if b, ok := v.([]byte); ok {
			return driverValue(b)
		}
	case "BigDecimal", "BigInteger":
		s, e := expressionString(v)
		if e != nil {
			return nil, e
		}
		r, ok := new(big.Rat).SetString(s)
		if ok && !strings.Contains(s, "/") && (name != "BigInteger" || r.IsInt()) {
			return s, nil
		}
	case "DateOnly", "SqlDate", "LocalDate", "TimeOnly", "SqlTime", "LocalTime", "SqlTimestamp", "Date", "LocalDateTime", "OffsetDateTime", "ZonedDateTime", "Instant":
		t, ok := v.(time.Time)
		if ok {
			u := t.UTC()
			switch name {
			case "DateOnly", "SqlDate", "LocalDate":
				return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC), nil
			case "TimeOnly", "SqlTime", "LocalTime":
				return time.Date(1970, 1, 1, u.Hour(), u.Minute(), u.Second(), u.Nanosecond(), time.UTC), nil
			}
			return t, nil
		}
	case "", "Object":
		switch n := v.(type) {
		case *big.Int:
			if n.IsInt64() {
				return n.Int64(), nil
			}
			return nil, fmt.Errorf("integer outside int64")
		case *big.Rat:
			f, _ := n.Float64()
			if !math.IsInf(f, 0) {
				return f, nil
			}
			return nil, fmt.Errorf("float overflow")
		}
		return driverValue(v)
	}
	return nil, fmt.Errorf("incompatible value for %s", strconv.Quote(name))
}
