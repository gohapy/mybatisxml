package mybatisxml

import (
	"errors"
	"fmt"
	"strings"
)

// Stage 表示错误发生阶段。
type Stage string

const (
	StageLoad    Stage = "load"
	StageParse   Stage = "parse"
	StageLink    Stage = "link"
	StageExpr    Stage = "expr"
	StageBind    Stage = "bind"
	StageBuild   Stage = "build"
	StageLiteral Stage = "literal"
)

var (
	ErrNotFound         = errors.New("statement not found")
	ErrAmbiguousID      = errors.New("ambiguous statement id")
	ErrMissingParameter = errors.New("missing parameter")
	ErrUnsupported      = errors.New("unsupported mapper feature")
	ErrInvalidDialect   = errors.New("invalid dialect")
	ErrInvalidOption    = errors.New("invalid load option")
	ErrLiteral          = errors.New("value cannot be rendered as a SQL literal")
)

// Error 是带阶段、语句和路径信息的结构化错误。
type Error struct {
	Stage       Stage
	StatementID string
	Source      SourcePos
	Path        string
	Attribute   string
	Err         error
}

func (e *Error) Error() string {
	location := e.Source.File
	if e.Source.Line > 0 {
		location = fmt.Sprintf("%s:%d:%d", location, e.Source.Line, e.Source.Column)
	}
	if location == "" {
		location = "mapper"
	}
	parts := []string{location}
	if e.StatementID != "" {
		parts = append(parts, e.StatementID)
	}
	if e.Stage != "" {
		parts = append(parts, string(e.Stage))
	}
	if e.Path != "" {
		parts = append(parts, e.Path)
	}
	if e.Attribute != "" {
		parts = append(parts, "@"+e.Attribute)
	}
	return fmt.Sprintf("%s: %v", strings.Join(parts, ": "), e.Err)
}

func (e *Error) Unwrap() error { return e.Err }
