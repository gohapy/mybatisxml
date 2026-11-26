package mybatisxml

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func completeSQL(bound *BoundSQL) (string, error) {
	var b strings.Builder
	last := 0
	for _, span := range bound.spans {
		b.WriteString(bound.SQL[last:span.start])
		value, err := sqlLiteral(bound.Args[span.arg], bound.Dialect)
		if err != nil {
			return "", &Error{Stage: StageLiteral, StatementID: bound.StatementID, Path: bound.Parameters[span.arg].Property, Err: err}
		}
		b.WriteString(value)
		last = span.end
	}
	b.WriteString(bound.SQL[last:])
	return b.String(), nil
}

func sqlLiteral(value any, dialect Dialect) (string, error) {
	if value == nil {
		return "NULL", nil
	}
	switch v := value.(type) {
	case bool:
		if dialect == SQLite {
			if v {
				return "1", nil
			}
			return "0", nil
		}
		if v {
			return "TRUE", nil
		}
		return "FALSE", nil
	case string:
		if !utf8.ValidString(v) || strings.IndexByte(v, 0) >= 0 {
			return "", ErrLiteral
		}
		if dialect == MySQL && (strings.ContainsRune(v, '\\') || strings.IndexFunc(v, unicode.IsControl) >= 0) {
			return "CONVERT(X'" + hex.EncodeToString([]byte(v)) + "' USING utf8mb4)", nil
		}
		if dialect == PostgreSQL && strings.ContainsRune(v, '\\') {
			return "E" + quoteString(strings.ReplaceAll(v, "\\", "\\\\")), nil
		}
		return quoteString(v), nil
	case []byte:
		encoded := hex.EncodeToString(v)
		if dialect == PostgreSQL {
			return "decode('" + encoded + "','hex')", nil
		}
		return "X'" + encoded + "'", nil
	case time.Time:
		if dialect == PostgreSQL {
			return quoteString(v.Format(time.RFC3339Nano)), nil
		}
		layout := "2006-01-02 15:04:05.999999999"
		if dialect == MySQL {
			layout = "2006-01-02 15:04:05.999999"
		}
		return quoteString(v.UTC().Format(layout)), nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64), nil
	default:
		return "", fmt.Errorf("%w: %T", ErrLiteral, value)
	}
}

func quoteString(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
