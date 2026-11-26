package mybatisxml

import (
	"fmt"
	"strings"
)

// 先确定数据库变体，再编译实际会执行的主语句和取键语句。
func compilePlan(d definition, parts []nodePart, databaseID string) (*statementPlan, error) {
	for _, part := range parts {
		if part.child == nil || part.child.name != "selectKey" {
			continue
		}
		for attr := range part.child.attrs {
			if !wordIn("keyProperty keyColumn resultType statementType order databaseId", attr) {
				return nil, &Error{Stage: StageParse, StatementID: d.id, Source: part.child.pos, Path: "selectKey", Attribute: attr, Err: fmt.Errorf("unknown selectKey attribute")}
			}
		}
	}
	for attr := range d.node.attrs {
		if !wordIn("id databaseId lang parameterType parameterMap resultType resultMap resultSetType statementType flushCache useCache timeout fetchSize resultOrdered resultSets useGeneratedKeys keyProperty keyColumn affectData", attr) {
			return nil, &Error{Stage: StageParse, StatementID: d.id, Source: d.source, Attribute: attr, Err: fmt.Errorf("unknown statement attribute")}
		}
	}
	p := &statementPlan{info: statementInfo(d), raw: d.node.raw}
	if lang := d.node.attrs["lang"]; lang != "" && lang != "xml" {
		return nil, &Error{Stage: StageParse, StatementID: d.id, Source: d.source, Err: ErrUnsupported}
	}
	var keys []definition
	for _, part := range parts {
		n := part.child
		if n != nil && n.name == "selectKey" {
			keys = append(keys, definition{id: d.id, databaseID: n.attrs["databaseId"], node: n, source: n.pos})
			continue
		}
		p.parts = append(p.parts, part)
	}
	selected, err := selectDefinitions(keys, databaseID)
	if err != nil {
		return nil, err
	}
	if len(selected) > 0 {
		n := selected[0].node
		a := n.attrs
		order := strings.ToUpper(a["order"])
		if order == "" {
			order = "AFTER"
		}
		if order != "BEFORE" && order != "AFTER" {
			return nil, &Error{Stage: StageParse, StatementID: d.id, Source: n.pos, Attribute: "order", Err: fmt.Errorf("invalid selectKey order")}
		}
		p.info.SelectKey = &SelectKeyInfo{Order: order, KeyProperty: a["keyProperty"], KeyColumn: a["keyColumn"], ResultType: a["resultType"], StatementType: a["statementType"], DatabaseID: a["databaseId"], Source: n.pos}
		p.selectKeyParts = n.parts
	}
	for _, group := range [][]nodePart{p.parts, p.selectKeyParts} {
		if err := compileNodes(group, d.id, d.node.name); err != nil {
			return nil, err
		}
	}
	return p, nil
}

var nodeAttrs = map[string]string{"if": "test", "when": "test", "otherwise": "", "choose": "", "where": "", "set": "", "trim": "prefix suffix prefixOverrides suffixOverrides", "foreach": "collection index item open close separator nullable", "bind": "name value"}

func compileNodes(parts []nodePart, id, parent string) error {
	seenDefault := false
	for i := range parts {
		part := &parts[i]
		n := part.child
		if n == nil {
			var err error
			part.template, err = compileText(part.text)
			if err != nil {
				return &Error{Stage: StageParse, StatementID: id, Source: part.pos, Err: err}
			}
			continue
		}
		fail := func(err error) error {
			return &Error{Stage: StageParse, StatementID: id, Source: n.pos, Path: n.name, Err: err}
		}
		attrs, ok := nodeAttrs[n.name]
		if !ok {
			return fail(fmt.Errorf("%w: <%s>", ErrUnsupported, n.name))
		}
		for k := range n.attrs {
			if !strings.Contains(" "+attrs+" ", " "+k+" ") {
				return fail(fmt.Errorf("unknown attribute %s", k))
			}
		}
		if parent == "choose" {
			if seenDefault || (n.name != "when" && n.name != "otherwise") {
				return fail(fmt.Errorf("invalid choose branch"))
			}
			seenDefault = n.name == "otherwise"
		} else if n.name == "when" || n.name == "otherwise" {
			return fail(fmt.Errorf("branch outside choose"))
		}
		var attr string
		switch n.name {
		case "if", "when":
			attr = "test"
		case "bind":
			attr = "value"
			if n.attrs["name"] == "" {
				return fail(fmt.Errorf("missing bind name"))
			}
		case "foreach":
			attr = "collection"
			if v, ok := n.attrs["nullable"]; ok && v != "true" && v != "false" {
				return &Error{Stage: StageParse, StatementID: id, Source: n.pos, Path: n.name, Attribute: "nullable", Err: fmt.Errorf("expected true or false")}
			}
		}
		if attr != "" {
			var err error
			n.program, err = parseExpression(n.attrs[attr])
			if err != nil {
				return &Error{Stage: StageExpr, StatementID: id, Source: n.pos, Path: n.name, Attribute: attr, Err: err}
			}
		}
		if err := compileNodes(n.parts, id, n.name); err != nil {
			return err
		}
	}
	return nil
}

type textSegment struct {
	text    string
	dynamic expr
}

// 加载时编译文本内的动态表达式，保留井号参数，供 foreach 改写和最终绑定。
func compileText(text string) ([]textSegment, error) {
	var segments []textSegment
	start := 0
	for cursor := 0; cursor < len(text); {
		i := strings.IndexAny(text[cursor:], "#$")
		if i < 0 {
			break
		}
		i += cursor
		cursor = i + 1
		if cursor == len(text) || text[cursor] != '{' {
			continue
		}
		end := strings.IndexByte(text[cursor+1:], '}')
		if end < 0 {
			return nil, fmt.Errorf("unterminated placeholder")
		}
		end += cursor + 1
		token := text[cursor+1 : end]
		if text[i] == '#' {
			if _, _, err := parseParameter(token); err != nil {
				return nil, err
			}
		} else {
			program, err := parseExpression(token)
			if err != nil {
				return nil, err
			}
			segments = append(segments, textSegment{text: text[start:i], dynamic: program})
			start = end + 1
		}
		cursor = end + 1
	}
	return append(segments, textSegment{text: text[start:]}), nil
}
