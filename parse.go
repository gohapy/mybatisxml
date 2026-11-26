package mybatisxml

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

func standardMapperDirective(directive string) bool {
	const prefix = `DOCTYPE mapper PUBLIC "-//mybatis.org//DTD Mapper 3.0//EN"`
	return directive == prefix+` "http://mybatis.org/dtd/mybatis-3-mapper.dtd"` ||
		directive == prefix+` "https://mybatis.org/dtd/mybatis-3-mapper.dtd"`
}

type node struct {
	name     string
	attrs    map[string]string
	children []*node
	parts    []nodePart
	pos      SourcePos
	start    int64
	raw      string
	program  expr
}

type nodePart struct {
	template []textSegment

	pos   SourcePos
	text  string
	child *node
}

type xmlDocument struct{ root *node }

func parseXML(name string, data []byte) (*xmlDocument, error) {
	if !utf8.Valid(data) {
		return nil, &Error{Stage: StageParse, Source: SourcePos{File: name}, Err: fmt.Errorf("invalid UTF-8")}
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var root *node
	stack := make([]*node, 0, 8)
	for {
		offset := decoder.InputOffset()
		line, column := decoder.InputPos()
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, &Error{Stage: StageParse, Source: SourcePos{File: name}, Err: err}
		}
		pos := SourcePos{File: name, Offset: offset, Line: line, Column: column}
		switch t := tok.(type) {
		case xml.StartElement:
			attrs := make(map[string]string, len(t.Attr))
			for _, attr := range t.Attr {
				if _, exists := attrs[attr.Name.Local]; exists {
					return nil, &Error{Stage: StageParse, Source: pos, Err: fmt.Errorf("duplicate attribute %s", attr.Name.Local)}
				}
				attrs[attr.Name.Local] = attr.Value
			}
			item := &node{name: t.Name.Local, attrs: attrs, pos: pos, start: decoder.InputOffset()}
			if len(stack) == 0 {
				if root != nil {
					return nil, &Error{Stage: StageParse, Source: pos, Err: fmt.Errorf("multiple XML roots")}
				}
				root = item
			} else {
				stack[len(stack)-1].children = append(stack[len(stack)-1].children, item)
				stack[len(stack)-1].parts = append(stack[len(stack)-1].parts, nodePart{child: item})
			}
			stack = append(stack, item)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, &Error{Stage: StageParse, Source: pos, Err: fmt.Errorf("unexpected closing element %q", t.Name.Local)}
			}
			closed := stack[len(stack)-1]
			if len(stack) == 2 && isStatementTag(closed.name) && offset >= closed.start {
				closed.raw = string(data[closed.start:offset])
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 0 && strings.TrimSpace(strings.TrimPrefix(string(t), "\uFEFF")) != "" {
				return nil, &Error{Stage: StageParse, Source: pos, Err: fmt.Errorf("text outside mapper")}
			}
			if len(stack) > 0 {
				value := string(t)

				stack[len(stack)-1].parts = append(stack[len(stack)-1].parts, nodePart{text: value, pos: pos})
			}
		case xml.Comment, xml.ProcInst:
			// 注释和处理指令不参与 SQL。
		case xml.Directive:
			directive := strings.TrimSpace(string(t))
			if !standardMapperDirective(directive) {
				return nil, &Error{Stage: StageParse, Source: pos, Err: fmt.Errorf("unsupported XML directive")}
			}
		}
	}
	if root == nil || root.name != "mapper" {
		return nil, &Error{Stage: StageParse, Source: SourcePos{File: name}, Err: fmt.Errorf("root element must be mapper")}
	}
	return &xmlDocument{root: root}, nil
}
