package mybatisxml

import (
	"database/sql/driver"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func TestRenderedSQLBoundaries(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`<foreach collection="xs" item="x" separator="UNION ALL">SELECT #{x}</foreach>`, "SELECT 1 UNION ALL SELECT 2"},
		{`<foreach collection="xs" item="x" open="SELECT" close="AS x" separator="+">#{x}</foreach>`, "SELECT 1 + 2 AS x"},
		{`<trim prefix="SET" suffixOverrides=", ">x=1,</trim> WHERE id=1`, "SET x=1 WHERE id=1"},
	} {
		b, err := query(t, tc.body).Build("q", PostgreSQL, map[string]any{"xs": []int{1, 2}})
		if err != nil {
			t.Fatal(err)
		}
		full, err := b.CompleteSQL()
		if err != nil || strings.Join(strings.Fields(full), " ") != tc.want {
			t.Errorf("%q: got %q, %v", tc.body, full, err)
		}
	}
}

func TestBindingScopeAndDottedKeys(t *testing.T) {
	// 动态文本生成的占位符也捕获当前迭代值，同名业务键仍由调用方持有。
	const body = `<if test="user.id == 7">#{user.id},#{_parameter['user.id']}</if>
	<foreach collection="xs" item="row" index="i" separator=",">${token},#{i}</foreach>`
	params := map[string]any{"user.id": 99, "user": map[string]int{"id": 7}, "token": "#{row.id}", "xs": []map[string]int{{"id": 11}, {"id": 22}}}
	s := query(t, body)
	want := []any{int64(7), int64(99), int64(11), int64(0), int64(22), int64(1)}
	b, err := s.Build("q", SQLite, params)
	if err != nil || !reflect.DeepEqual(b.Args, want) {
		t.Fatalf("got: %v, %v", b, err)
	}
	if b.Parameters[2].Property != "row.id" || b.Parameters[2].Source.Line != 2 {
		t.Fatalf("参数来源错误: %+v", b.Parameters[2])
	}
}

func TestInvalidNullableAndExpressionErrors(t *testing.T) {
	for _, value := range []string{"TRUE", "1", "False", ""} {
		_, err := LoadXMLString(`<mapper namespace="m"><select id="q"><foreach collection="xs" nullable="` + value + `">x</foreach></select></mapper>`)
		var detail *Error
		if !errors.As(err, &detail) || detail.Stage != StageParse || detail.Attribute != "nullable" {
			t.Errorf("nullable=%q: %v", value, err)
		}
	}
	for _, tc := range []struct{ body, path, attr string }{
		{`<if test="v">bad</if>`, "if", "test"},
		{`<choose><when test="v == v">bad</when></choose>`, "when", "test"},
		{`<bind name="x" value="1/0"/>`, "bind", "value"},
		{`<foreach collection="1/0" item="x">x</foreach>`, "foreach", "collection"},
	} {
		s := query(t, "\n"+tc.body)
		for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			b, err := s.Build("m.q", SQLite, map[string]any{"v": v})
			var detail *Error
			if b != nil || !errors.As(err, &detail) || detail.Stage != StageExpr || detail.Path != tc.path || detail.Attribute != tc.attr || detail.StatementID != "m.q" || detail.Source.Line != 2 {
				t.Errorf("%s: result=%v err=%+v", tc.body, b, detail)
			}
		}
	}
}

type nullableLabels []string

func (nullableLabels) Value() (driver.Value, error) { return "[]", nil }

func TestNilValuerWithHandlers(t *testing.T) {
	s := query(t, `SELECT #{v},#{v,typeHandler=org.apache.ibatis.type.StringTypeHandler}`)
	b, err := s.Build("q", SQLite, map[string]any{"v": nullableLabels(nil)})
	if err != nil {
		t.Fatal(err)
	}
	full, err := b.CompleteSQL()
	if err != nil || full != "SELECT '[]','[]'" {
		t.Fatal(full, err)
	}
}

func TestStatementLookupDiagnostics(t *testing.T) {
	files := fstest.MapFS{"a.xml": {Data: []byte(`<mapper namespace="a"><select id="q">a</select></mapper>`)}, "b.xml": {Data: []byte(`<mapper namespace="b"><select id="q">b</select></mapper>`)}}
	s, err := LoadDirFS(files)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id       string
		sentinel error
	}{{"missing", ErrNotFound}, {"q", ErrAmbiguousID}, {"a.q", ErrNotFound}} {
		_, err := s.BuildSelectKey(tc.id, MySQL)
		var detail *Error
		if !errors.Is(err, tc.sentinel) || !errors.As(err, &detail) || detail.Stage != StageBuild || detail.StatementID != tc.id {
			t.Errorf("%s: %v", tc.id, err)
		}
	}
}

func TestReservedForeachNamesAndMapperAttributes(t *testing.T) {
	for _, directive := range []string{
		`<!DOCTYPE mapper SYSTEM "external.dtd">`,
		`<!DOCTYPE mapper PUBLIC "custom" "https://example.com/custom.dtd">`,
	} {
		if _, err := LoadXMLString(directive + `<mapper namespace="m"/>`); err == nil {
			t.Fatalf("接受了非标准 DTD: %s", directive)
		}
	}
	for _, xmlText := range []string{
		`<mapper namespace="m" extra="x"/>`,
		`<mapper namespace="m"><sql id="x" extra="x">SELECT 1</sql></mapper>`,
		`<mapper namespace="m"><insert id="x"><selectKey extra="x">SELECT 1</selectKey></insert></mapper>`,
		`<mapper namespace="m"><select id="x"><include refid="x" extra="x"/></select></mapper>`,
	} {
		if _, err := LoadXMLString(xmlText); err == nil {
			t.Fatalf("接受了非法属性: %s", xmlText)
		}
	}
	s := query(t, `<foreach collection="xs" item="x">#{x}</foreach> #{__foreach_1_item}`)
	if _, err := s.Build("q", SQLite, map[string]any{"xs": []int{1}, "__foreach_1_item": 9}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("内部别名可被外部引用: %v", err)
	}
}

type nilPointerValuer struct{}

func (*nilPointerValuer) Value() (driver.Value, error) {
	panic("nil pointer Value must not be called")
}

func TestNilPointerValuerIsSQLNull(t *testing.T) {
	var value *nilPointerValuer
	b, err := query(t, "SELECT #{v}").Build("q", SQLite, map[string]any{"v": value})
	if err != nil {
		t.Fatal(err)
	}
	full, err := b.CompleteSQL()
	if err != nil || full != "SELECT NULL" {
		t.Fatalf("%q: %v", full, err)
	}
}
