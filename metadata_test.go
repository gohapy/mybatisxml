package mybatisxml

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestParameterMetadataAndHandlers(t *testing.T) {
	now := time.Date(2026, 11, 26, 10, 7, 2, 3, time.FixedZone("UTC+8", 8*3600))
	date := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	clock := time.Date(1970, 1, 1, 2, 7, 2, 3, time.UTC)
	for _, c := range []struct {
		names   string
		v, want any
	}{{"String NString", 7, "7"}, {"Character", "中", "中"}, {"Byte Short Integer Long", 13, int64(13)}, {"Boolean", true, true}, {"Float Double", 2.5, 2.5}, {"ByteArray", []byte{3}, []byte{3}}, {"BigInteger", "123456789123456789", "123456789123456789"}, {"BigDecimal", "125.30", "125.30"}, {"DateOnly SqlDate LocalDate", now, date}, {"TimeOnly SqlTime LocalTime", now, clock}, {"SqlTimestamp Date LocalDateTime OffsetDateTime ZonedDateTime Instant", now, now}, {"Object", 9, int64(9)}} {
		for _, name := range strings.Fields(c.names) {
			t.Run(name, func(t *testing.T) {
				handler := handlerPrefix + name + "TypeHandler"
				s := query(t, "#{v,jdbcType=varchar,typeHandler="+handler+",javaType=object,mode=INOUT,resultMap=map,jdbcTypeName=custom}")
				b, e := s.Build("q", MySQL, map[string]any{"v": c.v})
				if e != nil || !reflect.DeepEqual(b.Args, []any{c.want}) {
					t.Fatalf("got %v err %v", b, e)
				}
				p := b.Parameters[0]
				if p.Mode != "INOUT" || p.Property != "v" || p.Source.File != "<string>" || p.JDBCType != "VARCHAR" || p.JavaType != "object" || p.ResultMap != "map" || p.JDBCTypeName != "custom" || p.TypeHandler != handler {
					t.Fatal(p)
				}
			})
		}
	}
	for _, c := range []struct {
		name string
		v    any
	}{{"Byte", 128}, {"BigInteger", "1.1"}, {"Character", "ab"}, {"Boolean", 1}, {"Float", math.MaxFloat64}, {"ByteArray", "x"}, {"DateOnly", 1}} {
		s := query(t, "#{v,typeHandler="+handlerPrefix+c.name+"TypeHandler}")
		if _, e := s.Build("q", SQLite, map[string]any{"v": c.v}); e == nil {
			t.Error(c.name)
		}
	}
	b, e := query(t, "#{v:integer} #{v,numericScale=2}").Build("q", SQLite, map[string]any{"v": 3})
	if e != nil || b.Parameters[0].JDBCType != "INTEGER" || *b.Parameters[1].NumericScale != 2 {
		t.Fatal(b, e)
	}
}
func TestCrossFileOrigin(t *testing.T) {
	f := fstest.MapFS{"main.xml": {Data: []byte(`<mapper namespace="m"><select id="q"><include refid="cols"/></select></mapper>`)}, "fragment.xml": {Data: []byte("<mapper namespace='m'>\n<sql id='cols'><foreach collection='ids' item='id' separator=','>#{id:integer}</foreach></sql>\n</mapper>")}}
	s, e := LoadDirFS(f)
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.Build("q", SQLite, map[string]any{"ids": []int{1, 2}})
	if e != nil {
		t.Fatal(e)
	}
	for _, p := range b.Parameters {
		if p.Property != "id" || p.Source.File != "fragment.xml" || p.Source.Line != 2 {
			t.Fatal(p)
		}
	}
}
func TestMixedEntityForms(t *testing.T) {
	s, e := LoadXMLString(testMapperXML)
	if e != nil {
		t.Fatal(e)
	}
	c := testCustomer{ID: 17}
	f := testFilter{Status: "open", IDs: []int64{31, 45}}
	cm := map[string]any{"customerID": 17}
	fm := map[string]any{"status": "open", "ids": f.IDs}
	for _, d := range []Dialect{PostgreSQL, MySQL, SQLite} {
		var reference *BoundSQL
		for _, tc := range []struct {
			id string
			p  []any
		}{{"search", []any{c, f}}, {"search", []any{cm, fm}}, {"search", []any{&c, fm}}, {"searchNamed", []any{map[string]any{"customer": cm, "filter": f}}}} {
			b, e := s.Build(tc.id, d, tc.p...)
			if e != nil {
				t.Fatal(e)
			}
			if reference == nil {
				reference = b
			}
			if b.SQL != reference.SQL || !reflect.DeepEqual(b.Args, reference.Args) {
				t.Fatal(b)
			}
			expected, _ := reference.CompleteSQL()
			got, e := b.CompleteSQL()
			if e != nil || got != expected {
				t.Fatal(got, e)
			}
		}
	}
}
func TestXMLRejections(t *testing.T) {
	for _, xml := range []string{`<!DOCTYPE a [<!ENTITY test "hello">]><mapper namespace="s"/>`, `<mapper namespace="m"><bad/></mapper>`, `<mapper namespace="a" namespace="b"/>`, `<mapper namespace="m"><select id="q" bad="true"/></mapper>`, `<mapper namespace="m"/><mapper/>`, `text<mapper/>`} {
		s, e := LoadXMLString(xml)
		if e == nil || s != nil {
			t.Fatal(xml)
		}
	}
	if _, e := LoadXMLString(testMapperXML, nil); !errors.Is(e, ErrInvalidOption) {
		t.Fatal(e)
	}
}
