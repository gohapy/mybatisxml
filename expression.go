package mybatisxml

import (
	"fmt"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

type expr interface {
	eval(map[string]any) (any, error)
}
type propertyExpr struct {
	receiver expr
	name     string
}

func (e propertyExpr) eval(b map[string]any) (any, error) {
	v, err := e.receiver.eval(b)
	if err != nil {
		return nil, err
	}
	return expressionValue(resolveProperty(v, e.name))
}

type literalExpr struct{ value any }
type pathExpr struct {
	root     string
	segments []pathSegment
}
type unaryExpr struct {
	op    string
	value expr
}
type binaryExpr struct {
	op          string
	left, right expr
}
type ternaryExpr struct{ test, yes, no expr }
type callExpr struct {
	receiver expr
	name     string
	args     []expr
}
type pathSegment struct {
	key     string
	index   expr
	isIndex bool
}

type exprToken struct{ kind, text string }

var decimalToken = regexp.MustCompile(`^[0-9]+(?:\.[0-9]*)?(?:[eE][+-]?[0-9]+)?[lLfFdD]?`)

type exprLexer struct {
	input string
	pos   int
}

func parseExpression(input string) (expr, error) {
	lexer := exprLexer{input: strings.TrimSpace(input)}
	tokens, err := lexer.tokens()
	if err != nil {
		return nil, err
	}
	p := exprParser{tokens: tokens}
	value, err := p.parse(0)
	if err != nil {
		return nil, err
	}
	if p.peek().kind != "eof" {
		return nil, fmt.Errorf("unexpected token %q", p.peek().text)
	}
	return value, nil
}

func (l *exprLexer) tokens() ([]exprToken, error) {
	var result []exprToken
	for l.pos < len(l.input) {
		c := l.input[l.pos]
		r, width := utf8.DecodeRuneInString(l.input[l.pos:])
		if unicode.IsSpace(r) {
			l.pos += width
			continue
		}
		if strings.HasPrefix(l.input[l.pos:], "==") {
			result = append(result, exprToken{"op", "=="})
			l.pos += 2
			continue
		}
		if strings.ContainsRune("()[]{}# .,+-*/%?!<>:", rune(c)) {
			if c == '.' {
				result = append(result, exprToken{kind: "dot", text: "."})
				l.pos++
				continue
			}
			if strings.ContainsRune("+-*/%?!", rune(c)) {
				op := string(c)
				l.pos++
				if l.pos < len(l.input) && (l.input[l.pos] == '=' || (c == '&' && l.input[l.pos] == '&')) {
					op += string(l.input[l.pos])
					l.pos++
				}
				result = append(result, exprToken{kind: "op", text: op})
				continue
			}
			if c == '<' || c == '>' {
				op := string(c)
				l.pos++
				if l.pos < len(l.input) && l.input[l.pos] == '=' {
					op += "="
					l.pos++
				}
				result = append(result, exprToken{kind: "op", text: op})
				continue
			}
			result = append(result, exprToken{kind: string(c), text: string(c)})
			l.pos++
			continue
		}
		if c == '&' || c == '|' {
			op := string(c)
			l.pos++
			if l.pos < len(l.input) && l.input[l.pos] == c {
				op += string(c)
				l.pos++
			}
			result = append(result, exprToken{kind: "op", text: op})
			continue
		}
		if c == '\'' || c == '"' {
			quote := c
			l.pos++
			closed := false
			var b strings.Builder
			for l.pos < len(l.input) {
				c = l.input[l.pos]
				l.pos++
				if c == quote {
					closed = true
					break
				}
				if c == '\\' && l.pos < len(l.input) {
					next := l.input[l.pos]
					l.pos++
					switch next {
					case 'u':
						r, err := l.unicodeEscape()
						if err != nil {
							return nil, err
						}
						b.WriteRune(r)
					case 'b':
						b.WriteByte('\b')
					case 'f':
						b.WriteByte('\f')
					case 'n':
						b.WriteByte('\n')
					case 'r':
						b.WriteByte('\r')
					case 't':
						b.WriteByte('\t')
					default:
						b.WriteByte(next)
					}
				} else {
					b.WriteByte(c)
				}
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string")
			}
			result = append(result, exprToken{kind: "string", text: b.String()})
			continue
		}
		if c >= '0' && c <= '9' {
			token := decimalToken.FindString(l.input[l.pos:])
			l.pos += len(token)
			result = append(result, exprToken{"number", token})
			continue
		}
		if unicode.IsLetter(r) || c == '_' || c == '$' {
			start := l.pos
			l.pos += width
			for l.pos < len(l.input) {
				r, width := utf8.DecodeRuneInString(l.input[l.pos:])
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '$' {
					break
				}
				l.pos += width
			}
			result = append(result, exprToken{kind: "ident", text: l.input[start:l.pos]})
			continue
		}
		return nil, fmt.Errorf("invalid expression character %q", c)
	}
	result = append(result, exprToken{kind: "eof"})
	return result, nil
}

// Java 字符串转义以 UTF-16 代码单元计数，代理对合并为一个 Go rune。
func (l *exprLexer) unicodeEscape() (rune, error) {
	if len(l.input)-l.pos < 4 {
		return 0, fmt.Errorf("incomplete unicode escape")
	}
	x, err := strconv.ParseUint(l.input[l.pos:l.pos+4], 16, 16)
	if err != nil {
		return 0, err
	}
	l.pos += 4
	r := rune(x)
	if !utf16.IsSurrogate(r) {
		return r, nil
	}
	if r > 0xdbff || len(l.input)-l.pos < 6 || l.input[l.pos:l.pos+2] != "\\u" {
		return 0, fmt.Errorf("isolated surrogate")
	}
	y, err := strconv.ParseUint(l.input[l.pos+2:l.pos+6], 16, 16)
	if err != nil || y < 0xdc00 || y > 0xdfff {
		return 0, fmt.Errorf("invalid surrogate pair")
	}
	l.pos += 6
	return utf16.DecodeRune(r, rune(y)), nil
}

type exprParser struct {
	tokens []exprToken
	pos    int
}

func (p *exprParser) peek() exprToken { return p.tokens[p.pos] }
func (p *exprParser) next() exprToken { t := p.peek(); p.pos++; return t }
func (p *exprParser) accept(kind, text string) bool {
	if p.peek().kind == kind && (text == "" || p.peek().text == text) {
		p.pos++
		return true
	}
	return false
}

func precedence(t exprToken) int {
	if t.kind != "op" && t.kind != "ident" {
		return -1
	}
	switch t.text {
	case "or", "||":
		return 1
	case "and", "&&":
		return 2
	case "==", "!=", "eq", "neq":
		return 3
	case "<", "<=", ">", ">=", "lt", "lte", "gt", "gte":
		return 4
	case "+", "-":
		return 5
	case "*", "/", "%":
		return 6
	default:
		return -1
	}
}

func (p *exprParser) parse(min int) (expr, error) {
	left, err := p.prefix()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		prec := precedence(t)
		if prec < min {
			break
		}
		p.next()
		right, err := p.parse(prec + 1)
		if err != nil {
			return nil, err
		}
		left = binaryExpr{op: t.text, left: left, right: right}
	}
	if min == 0 && p.accept("op", "?") {
		var yes expr
		var err error
		if p.peek().kind != ":" {
			yes, err = p.parse(0)
		}
		if err != nil {
			return nil, err
		}
		if !p.accept(":", "") {
			return nil, fmt.Errorf("ternary expression requires ':'")
		}
		no, err := p.parse(0)
		if err != nil {
			return nil, err
		}
		left = ternaryExpr{test: left, yes: yes, no: no}
	}
	return left, nil
}

func (p *exprParser) prefix() (expr, error) {
	t := p.next()
	if t.kind == "op" && (t.text == "!" || t.text == "+" || t.text == "-") {
		value, err := p.parse(7)
		return unaryExpr{op: t.text, value: value}, err
	}
	if t.kind == "(" {
		value, err := p.parse(0)
		if err != nil {
			return nil, err
		}
		if !p.accept(")", "") {
			return nil, fmt.Errorf("missing ')'")
		}
		return p.postfix(value)
	}
	if t.kind == "{" || t.kind == "#" {
		return p.collection(t.kind == "#")
	}
	var value expr
	switch t.kind {
	case "string":
		value = literalExpr{value: t.text}
	case "number":
		isFloat := strings.ContainsAny(t.text, ".eEfFdD")
		t.text = strings.TrimRight(t.text, "lLfFdD")
		if isFloat {
			n, err := strconv.ParseFloat(t.text, 64)
			if err != nil {
				return nil, err
			}
			value = literalExpr{value: n}
		} else {
			n, ok := new(big.Int).SetString(t.text, 10)
			if !ok {
				return nil, fmt.Errorf("invalid integer")
			}
			value = literalExpr{value: compactInteger(n)}
		}
	case "ident":
		switch t.text {
		case "null":
			value = literalExpr{}
		case "true":
			value = literalExpr{value: true}
		case "false":
			value = literalExpr{value: false}
		case "not":
			v, err := p.parse(7)
			return unaryExpr{op: "!", value: v}, err
		default:
			value = pathExpr{root: t.text}
		}
	default:
		return nil, fmt.Errorf("unexpected token %q", t.text)
	}
	return p.postfix(value)
}

func (p *exprParser) postfix(value expr) (expr, error) {
	for {
		if p.accept("dot", "") {
			name := p.next()
			if name.kind != "ident" {
				return nil, fmt.Errorf("property name expected")
			}
			if p.accept("(", "") {
				args, err := p.arguments()
				if err != nil {
					return nil, err
				}
				if _, ok := methodArity[name.text]; !ok {
					return nil, fmt.Errorf("%w: method %s", ErrUnsupported, name.text)
				}
				value = callExpr{receiver: value, name: name.text, args: args}
			} else if path, ok := value.(pathExpr); ok {
				path.segments = append(path.segments, pathSegment{key: name.text})
				value = path
			} else {
				value = propertyExpr{value, name.text}
			}
			continue
		}
		if p.accept("[", "") {
			index, err := p.parse(0)
			if err != nil {
				return nil, err
			}
			if !p.accept("]", "") {
				return nil, fmt.Errorf("missing ']'")
			}
			if path, ok := value.(pathExpr); ok {
				path.segments = append(path.segments, pathSegment{index: index, isIndex: true})
				value = path
			} else {
				value = callExpr{receiver: value, name: "index", args: []expr{index}}
			}
			continue
		}
		break
	}
	return value, nil
}

func (p *exprParser) arguments() ([]expr, error) {
	var args []expr
	if p.accept(")", "") {
		return args, nil
	}
	for {
		arg, err := p.parse(0)
		if err != nil {
			return nil, err
		}
		args = append(args, arg)
		if p.accept(")", "") {
			return args, nil
		}
		if !p.accept(",", "") {
			return nil, fmt.Errorf("argument separator expected")
		}
	}
}

func (e literalExpr) eval(map[string]any) (any, error) { return e.value, nil }
func (e pathExpr) eval(bindings map[string]any) (any, error) {
	return expressionValue(e.resolve(bindings))
}

// 表达式读到非有限数时立即报告错误；短路跳过的分支不会读取该值。
func expressionValue(value any, err error) (any, error) {
	if err == nil {
		r := reflect.ValueOf(value)
		if r.Kind() == reflect.Float32 || r.Kind() == reflect.Float64 {
			if n := r.Float(); math.IsNaN(n) || math.IsInf(n, 0) {
				return nil, fmt.Errorf("non-finite float")
			}
		}
	}
	return value, err
}

func (e pathExpr) resolve(bindings map[string]any) (any, error) {
	value, ok := bindings[e.root]
	if !ok {
		root := bindings["_parameter"]
		if root == nil {
			return nil, fmt.Errorf("%w: %s", ErrMissingParameter, e.root)
		}
		var err error
		value, err = resolveProperty(root, e.root)
		if err != nil {
			return nil, err
		}
	}
	return e.descend(value, bindings)
}

func (e pathExpr) descend(value any, bindings map[string]any) (any, error) {
	for _, segment := range e.segments {
		var err error
		if segment.isIndex {
			key, err2 := segment.index.eval(bindings)
			if err2 != nil {
				return nil, err2
			}
			value, err = resolveIndex(value, key)
		} else {
			value, err = resolveProperty(value, segment.key)
		}
		if err != nil {
			return nil, err
		}
	}
	return value, nil
}
func (e unaryExpr) eval(b map[string]any) (any, error) {
	v, err := e.value.eval(b)
	if err != nil {
		return nil, err
	}
	switch e.op {
	case "!":
		return !truthy(v), nil
	case "+", "-":
		return applyBinary(e.op, int64(0), v)
	}
	return nil, fmt.Errorf("unsupported unary operator %s", e.op)
}
func (e binaryExpr) eval(b map[string]any) (any, error) {
	l, err := e.left.eval(b)
	if err != nil {
		return nil, err
	}
	if e.op == "and" || e.op == "&&" {
		if !truthy(l) {
			return false, nil
		}
		r, err := e.right.eval(b)
		return truthyValue(r, err)
	}
	if e.op == "or" || e.op == "||" {
		if truthy(l) {
			return true, nil
		}
		r, err := e.right.eval(b)
		return truthyValue(r, err)
	}
	r, err := e.right.eval(b)
	if err != nil {
		return nil, err
	}
	return applyBinary(e.op, l, r)
}
func (e ternaryExpr) eval(b map[string]any) (any, error) {
	t, err := e.test.eval(b)
	if err != nil {
		return nil, err
	}
	if truthy(t) {
		if e.yes == nil {
			return t, nil
		}
		return e.yes.eval(b)
	}
	return e.no.eval(b)
}
func (e callExpr) eval(b map[string]any) (any, error) {
	receiver, err := e.receiver.eval(b)
	if err != nil {
		return nil, err
	}
	args := make([]any, len(e.args))
	for i, arg := range e.args {
		args[i], err = arg.eval(b)
		if err != nil {
			return nil, err
		}
	}
	if e.name == "index" && len(args) == 1 {
		return expressionValue(resolveIndex(receiver, args[0]))
	}
	return expressionValue(callMethod(receiver, e.name, args))
}

func truthyValue(v any, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return truthy(v), nil
}
func truthy(value any) bool {
	if nullValue(value) {
		return false
	}
	if v, ok := value.(bool); ok {
		return v
	}
	if n, ok := exactNumber(value); ok {
		return n.Sign() != 0
	}
	return true
}
