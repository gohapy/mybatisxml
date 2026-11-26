package mybatisxml

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode"
)

type renderState struct {
	bindings    map[string]any
	loop        *iteration
	statementID string
}

// 循环值只保存在对应参数的位置上，模板仍只能访问公开的 item 和 index。
type iteration struct {
	parent              *iteration
	itemName, indexName string
	item, index         any
}

type tokenOrigin struct {
	offset   int
	source   SourcePos
	value    any
	captured bool
}

type fragment struct {
	text   string
	tokens []tokenOrigin
}

// 子片段经拼接或 trim 后，占位符来源必须跟随实际输出的位置移动。
type fragmentBuilder struct {
	strings.Builder
	tokens []tokenOrigin
}

func (b *fragmentBuilder) append(f fragment) {
	for _, token := range f.tokens {
		token.offset += b.Len()
		b.tokens = append(b.tokens, token)
	}
	b.WriteString(f.text)
}

func (b *fragmentBuilder) fragment() fragment { return fragment{b.String(), b.tokens} }

func (f fragment) slice(start, end int) fragment {
	tokens := f.tokens[:0]
	for _, token := range f.tokens {
		if token.offset >= start && token.offset < end {
			token.offset -= start
			tokens = append(tokens, token)
		}
	}
	return fragment{f.text[start:end], tokens}
}

func (f fragment) trimmed() fragment {
	left := strings.TrimLeftFunc(f.text, unicode.IsSpace)
	start := len(f.text) - len(left)
	return f.slice(start, start+len(strings.TrimRightFunc(left, unicode.IsSpace)))
}

func (s *renderState) fragment(text string, source SourcePos) fragment {
	f := fragment{text: text}
	for pos := 0; pos < len(text); {
		start := strings.Index(text[pos:], "#{")
		if start < 0 {
			break
		}
		start += pos
		token := text[start+2:]
		end := strings.IndexByte(token, '}')
		mark := tokenOrigin{offset: start, source: source}
		if end < 0 {
			f.tokens = append(f.tokens, mark)
			break
		}
		// 左方括号不是 MyBatis foreach 的根名边界，例如 item[0] 仍查最终参数根。
		root := strings.TrimSpace(token[:end])
		if i := strings.IndexAny(root, ".,: \t\r\n"); i >= 0 {
			root = root[:i]
		}
		for loop := s.loop; root != "" && loop != nil; loop = loop.parent {
			if root == loop.itemName {
				mark.value, mark.captured = loop.item, true
				break
			}
			if root == loop.indexName {
				mark.value, mark.captured = loop.index, true
				break
			}
		}
		f.tokens = append(f.tokens, mark)
		pos = start + 3 + end
	}
	return f
}

func renderParts(parts []nodePart, state *renderState) (fragment, error) {
	var b fragmentBuilder
	for i, part := range parts {
		if i > 0 {
			b.WriteByte(' ')
		}
		if part.child == nil {
			value, err := renderText(part.template, state.bindings)
			if err != nil {
				return fragment{}, &Error{Stage: StageExpr, StatementID: state.statementID, Source: part.pos, Err: err}
			}
			b.append(state.fragment(value, part.pos))
			continue
		}
		f, err := renderNode(part.child, state)
		if err != nil {
			return fragment{}, err
		}
		b.append(f)
	}
	return b.fragment(), nil
}

func (s *renderState) eval(n *node, attr string) (any, error) {
	v, err := n.program.eval(s.bindings)
	if err != nil {
		return nil, &Error{Stage: StageExpr, StatementID: s.statementID, Source: n.pos, Path: n.name, Attribute: attr, Err: err}
	}
	return v, nil
}

func renderNode(n *node, state *renderState) (fragment, error) {
	switch n.name {
	case "if":
		v, err := state.eval(n, "test")
		if err != nil || !truthy(v) {
			return fragment{}, err
		}
	case "choose":
		for _, branch := range n.children {
			if branch.name == "when" {
				v, err := state.eval(branch, "test")
				if err != nil {
					return fragment{}, err
				}
				if !truthy(v) {
					continue
				}
			}
			return renderParts(branch.parts, state)
		}
		return fragment{}, nil
	case "where", "set", "trim":
		f, err := renderParts(n.parts, state)
		if err != nil {
			return fragment{}, err
		}
		switch n.name {
		case "where":
			return state.trimSQL(f, n, "WHERE", "", "AND |OR |AND\t|OR\t|AND\n|OR\n|AND\r|OR\r", ""), nil
		case "set":
			return state.trimSQL(f, n, "SET", "", ",", ","), nil
		default:
			return state.trimSQL(f, n, n.attrs["prefix"], n.attrs["suffix"], n.attrs["prefixOverrides"], n.attrs["suffixOverrides"]), nil
		}
	case "foreach":
		return renderForeach(n, state)
	case "bind":
		value, err := state.eval(n, "value")
		if err != nil {
			return fragment{}, err
		}
		state.bindings[n.attrs["name"]] = value
		return fragment{}, nil
	}
	return renderParts(n.parts, state)
}

func renderForeach(n *node, state *renderState) (fragment, error) {
	collection, err := state.eval(n, "collection")
	if err != nil {
		return fragment{}, err
	}
	if nullValue(collection) {
		if n.attrs["nullable"] == "true" {
			return fragment{}, nil
		}
		return fragment{}, &Error{Stage: StageBuild, StatementID: state.statementID, Source: n.pos, Path: n.name, Attribute: "collection", Err: fmt.Errorf("foreach collection is nil")}
	}
	values, indexes, err := foreachValues(collection)
	if err != nil {
		return fragment{}, &Error{Stage: StageBuild, StatementID: state.statementID, Source: n.pos, Path: n.name, Attribute: "collection", Err: err}
	}
	if len(values) == 0 {
		return fragment{}, nil
	}
	loop := iteration{parent: state.loop, itemName: n.attrs["item"], indexName: n.attrs["index"]}
	var b fragmentBuilder
	// 每个 SQL 片段都用空格连接，包含关键字的 open、separator、close 也保持词法边界。
	appendPart := func(part fragment) {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.append(part)
	}
	if open := n.attrs["open"]; open != "" {
		appendPart(state.fragment(open, n.pos))
	}
	produced := false
	for i, value := range values {
		loop.item, loop.index = value, indexes[i]
		if loop.indexName != "" {
			state.bindings[loop.indexName] = loop.index
		}
		if loop.itemName != "" {
			state.bindings[loop.itemName] = loop.item
		}
		state.loop = &loop
		part, err := renderParts(n.parts, state)
		state.loop = loop.parent
		if err != nil {
			return fragment{}, err
		}
		if strings.TrimSpace(part.text) == "" {
			continue
		}
		if sep := n.attrs["separator"]; produced && sep != "" {
			appendPart(state.fragment(sep, n.pos))
		}
		appendPart(part)
		produced = true
	}
	if close := n.attrs["close"]; close != "" {
		appendPart(state.fragment(close, n.pos))
	}
	delete(state.bindings, loop.itemName)
	delete(state.bindings, loop.indexName)
	return b.fragment(), nil
}

func foreachValues(value any) ([]any, []any, error) {
	rv := reflect.ValueOf(value)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, nil, nil
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Array, reflect.Slice:
		values := make([]any, rv.Len())
		indexes := make([]any, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			values[i] = rv.Index(i).Interface()
			indexes[i] = i
			if entry, ok := values[i].(mapEntry); ok {
				values[i] = entry.value
				indexes[i] = entry.key
			}
		}
		return values, indexes, nil
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return nil, nil, ErrUnsupported
		}
		keys := make([]string, 0, rv.Len())
		for _, key := range rv.MapKeys() {
			keys = append(keys, key.String())
		}
		slices.Sort(keys)
		values := make([]any, len(keys))
		indexes := make([]any, len(keys))
		for i, key := range keys {
			indexes[i] = key
			values[i] = rv.MapIndex(reflect.ValueOf(key).Convert(rv.Type().Key())).Interface()
		}
		return values, indexes, nil
	default:
		return nil, nil, ErrUnsupported
	}
}

func (s *renderState) trimSQL(f fragment, n *node, prefix, suffix, prefixOverrides, suffixOverrides string) fragment {
	f = f.trimmed()
	if f.text == "" {
		return f
	}
	for _, word := range strings.Split(prefixOverrides, "|") {
		if word != "" && strings.HasPrefix(strings.ToUpper(f.text), strings.ToUpper(word)) {
			f = f.slice(len(strings.TrimSpace(word)), len(f.text)).trimmed()
			break
		}
	}
	for _, word := range strings.Split(suffixOverrides, "|") {
		// MyBatis 允许后缀规则在 SQL 边缘省略外侧空格，例如 ", " 也能去掉结尾逗号。
		trimmed := strings.TrimSpace(word)
		upper := strings.ToUpper(f.text)
		if trimmed != "" && (strings.HasSuffix(upper, strings.ToUpper(word)) || strings.HasSuffix(upper, strings.ToUpper(trimmed))) {
			f = f.slice(0, len(f.text)-len(trimmed)).trimmed()
			break
		}
	}
	var b fragmentBuilder
	if prefix != "" {
		b.append(s.fragment(prefix, n.pos))
		b.WriteByte(' ')
	}
	b.append(f)
	if suffix != "" {
		b.WriteByte(' ')
		b.append(s.fragment(suffix, n.pos))
	}
	return b.fragment()
}

func renderText(template []textSegment, bindings map[string]any) (string, error) {
	var out strings.Builder
	for _, segment := range template {
		out.WriteString(segment.text)
		if segment.dynamic == nil {
			continue
		}
		v, err := segment.dynamic.eval(bindings)
		if err != nil {
			return "", err
		}
		str, err := expressionString(v)
		if err != nil {
			return "", err
		}
		out.WriteString(str)
	}
	return out.String(), nil
}
func parseAndEval(input string, bindings map[string]any) (any, error) {
	expression, err := parseExpression(input)
	if err != nil {
		return nil, err
	}
	return expression.eval(bindings)
}
