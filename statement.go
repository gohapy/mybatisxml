package mybatisxml

import (
	"reflect"
)

// Extract 返回语句的 XML 内文，保留动态标签和占位符。
func (s *StatementSet) Extract(id string) (string, error) {
	plan, err := s.find(id)
	if err != nil {
		return "", err
	}
	return plan.raw, nil
}

// Build 根据语句 ID、方言和零个或多个参数生成参数化 SQL。
func (s *StatementSet) Build(id string, dialect Dialect, params ...any) (*BoundSQL, error) {
	return s.buildParts(id, dialect, params, false)
}

// BuildSelectKey 生成语句中 selectKey 子语句的 SQL。
func (s *StatementSet) BuildSelectKey(id string, dialect Dialect, params ...any) (*BoundSQL, error) {
	return s.buildParts(id, dialect, params, true)
}

func (s *StatementSet) buildParts(id string, dialect Dialect, params []any, selectKey bool) (*BoundSQL, error) {
	if dialect != PostgreSQL && dialect != MySQL && dialect != SQLite {
		return nil, &Error{Stage: StageBuild, StatementID: id, Err: ErrInvalidDialect}
	}
	plan, err := s.find(id)
	if err != nil {
		return nil, err
	}
	parts := plan.parts
	if selectKey {
		if plan.info.SelectKey == nil {
			return nil, &Error{Stage: StageBuild, StatementID: plan.info.ID, Source: plan.info.Source, Path: "selectKey", Err: ErrNotFound}
		}
		parts = plan.selectKeyParts
	}
	for _, p := range params {
		t := reflect.TypeOf(p)
		if t != nil && t.Kind() == reflect.Map && t.Key().Kind() != reflect.String {
			return nil, &Error{Stage: StageBind, StatementID: plan.info.ID, Err: ErrUnsupported}
		}
	}
	bindings := newBindings(params)
	bindings["_databaseId"] = nil
	if s.databaseID != "" {
		bindings["_databaseId"] = s.databaseID
	}
	state := renderState{bindings: bindings, statementID: plan.info.ID}
	f, err := renderParts(parts, &state)
	if err != nil {
		return nil, err
	}
	return bindSQL(plan.info.ID, dialect, f.trimmed(), bindings)
}

func (s *StatementSet) find(id string) (*statementPlan, error) {
	if plan, ok := s.statements[id]; ok {
		return plan, nil
	}
	ids := s.short[id]
	if len(ids) == 1 {
		return s.statements[ids[0]], nil
	}
	if len(ids) > 1 {
		return nil, &Error{Stage: StageBuild, StatementID: id, Err: ErrAmbiguousID}
	}
	return nil, &Error{Stage: StageBuild, StatementID: id, Err: ErrNotFound}
}
