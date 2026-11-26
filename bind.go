package mybatisxml

import (
	"fmt"
	"strconv"
	"strings"
)

type bindSpan struct{ start, end, arg int }

func bindSQL(statementID string, dialect Dialect, f fragment, bindings map[string]any) (*BoundSQL, error) {
	text := f.text
	var sql strings.Builder
	var args []any
	var parameters []Parameter
	var spans []bindSpan
	for pos := 0; pos < len(text); {
		start := strings.Index(text[pos:], "#{")
		if start < 0 {
			sql.WriteString(text[pos:])
			break
		}
		start += pos
		sql.WriteString(text[pos:start])
		var mark tokenOrigin
		for len(f.tokens) > 0 && f.tokens[0].offset <= start {
			if f.tokens[0].offset == start {
				mark = f.tokens[0]
			}
			f.tokens = f.tokens[1:]
		}
		end := strings.IndexByte(text[start+2:], '}')
		if end < 0 {
			return nil, &Error{Stage: StageBind, StatementID: statementID, Source: mark.source, Err: fmt.Errorf("unterminated parameter token")}
		}
		end += start + 2
		token := strings.TrimSpace(text[start+2 : end])
		parameter, path, err := parseParameter(token)
		if err != nil {
			return nil, &Error{Stage: StageBind, StatementID: statementID, Source: mark.source, Err: err}
		}
		var value any
		if strings.HasPrefix(path.root, "__foreach_") && !mark.captured {
			return nil, &Error{Stage: StageBind, StatementID: statementID, Source: mark.source, Path: parameter.Property, Err: ErrUnsupported}
		}
		if mark.captured {
			value, err = path.descend(mark.value, bindings)
		} else {
			value, err = path.resolve(bindings)
		}
		if err == nil {
			value, err = convertParameter(parameter, value)
		}
		if err != nil {
			return nil, &Error{Stage: StageBind, StatementID: statementID, Source: mark.source, Path: parameter.Property, Err: err}
		}
		parameter.Source = mark.source
		argIndex := len(args)
		args = append(args, value)
		parameters = append(parameters, parameter)
		placeholder := "?"
		if dialect == PostgreSQL {
			placeholder = "$" + strconv.Itoa(argIndex+1)
		}
		spanStart := sql.Len()
		sql.WriteString(placeholder)
		spans = append(spans, bindSpan{start: spanStart, end: sql.Len(), arg: argIndex})
		pos = end + 1
	}
	return &BoundSQL{SQL: sql.String(), Args: args, Parameters: parameters, Dialect: dialect, StatementID: statementID, spans: spans}, nil
}

// 数字开头的根名仅在绑定路径中表示 MyBatis 的位置参数，表达式中的数字仍是字面量。
func parseBindingPath(path string) (pathExpr, error) {
	input := path
	if path[0] >= '0' && path[0] <= '9' {
		end := strings.IndexAny(path, ".[ ")
		if end < 0 {
			end = len(path)
		}
		if _, err := strconv.ParseUint(path[:end], 10, 64); err != nil {
			return pathExpr{}, fmt.Errorf("invalid positional parameter")
		}
		input = "_" + path
	}
	e, err := parseExpression(input)
	if err != nil {
		return pathExpr{}, err
	}
	p, ok := e.(pathExpr)
	if !ok {
		return pathExpr{}, fmt.Errorf("expected parameter path")
	}
	if input != path {
		p.root = p.root[1:]
	}
	return p, nil
}
func parseParameter(input string) (Parameter, pathExpr, error) {
	// 下标内的逗号与冒号属于 Map 键，只有路径外的分隔符引入元数据。
	split := len(input)
	var quote rune
	depth := 0
	escaped := false
	for i, r := range input {
		if quote != 0 {
			if escaped {
				escaped = false
			} else if r == '\\' {
				escaped = true
			} else if r == quote {
				quote = 0
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
		case '[':
			depth++
		case ']':
			depth--
		case ',', ':':
			if depth == 0 {
				split = i
			}
		}
		if split != len(input) {
			break
		}
	}
	path := input[:split]
	rest := input[split:]
	var legacy, tail string
	if strings.HasPrefix(rest, ":") {
		legacy, tail, _ = strings.Cut(rest[1:], ",")
	} else {
		tail = strings.TrimPrefix(rest, ",")
	}
	parameter := Parameter{Property: strings.TrimSpace(path), Mode: "IN", JDBCType: strings.ToUpper(strings.TrimSpace(legacy))}
	if parameter.Property == "" {
		return Parameter{}, pathExpr{}, fmt.Errorf("empty property")
	}
	parsed, err := parseBindingPath(parameter.Property)
	if err != nil {
		return Parameter{}, pathExpr{}, err
	}
	for _, item := range strings.Split(tail, ",") {
		if item == "" {
			continue
		}
		keyValue := strings.SplitN(item, "=", 2)
		if len(keyValue) != 2 {
			return Parameter{}, pathExpr{}, fmt.Errorf("invalid parameter option")
		}
		key, value := strings.TrimSpace(keyValue[0]), strings.TrimSpace(keyValue[1])
		switch key {
		case "javaType":
			parameter.JavaType = value
		case "jdbcType":
			parameter.JDBCType = strings.ToUpper(value)
		case "mode":
			parameter.Mode = strings.ToUpper(value)
		case "resultMap":
			parameter.ResultMap = value
		case "jdbcTypeName":
			parameter.JDBCTypeName = value
		case "typeHandler":
			parameter.TypeHandler = value
		case "numericScale":
			n, err := strconv.Atoi(value)
			if err != nil {
				return Parameter{}, pathExpr{}, err
			}
			if n < 0 {
				return Parameter{}, pathExpr{}, fmt.Errorf("negative numericScale")
			}
			parameter.NumericScale = &n
		default:
			return Parameter{}, pathExpr{}, fmt.Errorf("unknown parameter attribute %s", key)
		}
	}
	return parameter, parsed, validateParameter(parameter)
}
