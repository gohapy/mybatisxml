package mybatisxml

import (
	"database/sql/driver"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

func query(t *testing.T, body string) *StatementSet {
	t.Helper()
	s, e := LoadXMLString(`<mapper namespace="m"><select id="q">` + body + `</select></mapper>`)
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func TestLoadDirectoryAndSource(t *testing.T) {
	const raw = "\n<!--原文--><![CDATA[SELECT 'a  b']]><include refid='cols'/>\n"
	f := fstest.MapFS{"a.xml": {Data: []byte("<mapper namespace='m'><select id='q'>" + raw + "</select></mapper>")}, "sub/b.xml": {Data: []byte("<mapper namespace='m'><sql id='cols'>, id</sql></mapper>")}, "other.txt": {Data: []byte("ignored")}}
	s, e := LoadDirFS(f)
	if e != nil {
		t.Fatal(e)
	}
	str, e := s.Extract("q")
	if e != nil || str != raw {
		t.Fatal(str, e)
	}
	b, e := s.Build("q", SQLite)
	if e != nil || !strings.Contains(b.SQL, "'a  b'") {
		t.Fatal(b, e)
	}
	path := filepath.Join(t.TempDir(), "a.xml")
	if e := os.WriteFile(path, []byte(testMapperXML), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := LoadXMLFile(path); e != nil {
		t.Fatal(e)
	}
	for name, fc := range map[string]fstest.MapFS{"empty": {}, "cycle": {"a.xml": {Data: []byte(`<mapper namespace="m"><sql id="a"><include refid="a"/></sql><select id="q"><include refid="a"/></select></mapper>`)}}, "missing": {"a.xml": f["a.xml"]}} {
		t.Run(name, func(t *testing.T) {
			s, e := LoadDirFS(fc)
			if e == nil || s != nil {
				t.Fatal(s, e)
			}
		})
	}
}
func TestVariantsAndIsolation(t *testing.T) {
	f := fstest.MapFS{"a.xml": {Data: []byte(`<mapper namespace="a"><insert id="z">generic</insert><insert id="z" databaseId="db">specific<selectKey>default</selectKey><selectKey order="before" databaseId="db">chosen</selectKey></insert></mapper>`)}, "b.xml": {Data: []byte(`<mapper namespace="b"><select id="z">other</select></mapper>`)}}
	s, e := LoadDirFS(f, WithDatabaseID("db"))
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.Build("z", SQLite); !errors.Is(e, ErrAmbiguousID) {
		t.Fatal(e)
	}
	b, e := s.Build("a.z", SQLite)
	if e != nil || b.SQL != "specific" {
		t.Fatal(b, e)
	}
	k, e := s.BuildSelectKey("a.z", SQLite)
	if e != nil || k.SQL != "chosen" {
		t.Fatal(k, e)
	}
	for info := range s.Statements() {
		if info.ID != "a.z" || info.SelectKey.Order != "BEFORE" {
			t.Fatal(info)
		}
		info.SelectKey.Order = "wrong"
		info.Attributes["x"] = "x"
		break
	}
	for info := range s.Statements() {
		if info.Attributes["x"] != "" || info.ID == "a.z" && info.SelectKey.Order != "BEFORE" {
			t.Fatal(info)
		}
	}
}
func TestIncludeVariables(t *testing.T) {
	const xml = `<mapper namespace="m"><sql id="cols">${col}, ${next}</sql><select id="q"><include refid="${ref}"><property name="col" value="local"/></include></select></mapper>`
	vars := map[string]string{"ref": "cols", "col": "global"}
	opt := WithVariables(vars)
	vars["ref"] = "wrong"
	s, e := LoadXMLString(xml, opt)
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.Build("q", MySQL, map[string]any{"next": "#{v}", "v": "x"})
	if e != nil || b.SQL != "local, ?" || b.Args[0] != "x" {
		t.Fatal(b, e)
	}
}
func TestParams(t *testing.T) {
	type Inner struct {
		ID int `db:"id"`
	}
	type Outer struct {
		*Inner
		Hidden int    `db:"-"`
		Both   string `json:"title,omitempty" mybatis:"label"`
	}
	v := Outer{&Inner{3}, 99, "ok"}
	for _, c := range []struct {
		path   string
		params []any
		want   any
	}{{"id", []any{&v}, int64(3)}, {"title", []any{v}, "ok"}, {"label", []any{v}, "ok"}, {"param2.items[0].id", []any{v, map[string]any{"items": []Outer{v}}}, int64(3)}, {"map['a.b']", []any{map[string]any{"map": map[string]int{"a.b": 4}}}, int64(4)}, {"array[0]", []any{[1]int{7}}, int64(7)}, {"list[0]", []any{[]int{7}}, int64(7)}, {"absent", []any{map[string]int{}}, nil}, {"_parameter", []any{5}, int64(5)}} {
		t.Run(c.path, func(t *testing.T) {
			b, e := query(t, "#{"+c.path+"}").Build("q", SQLite, c.params...)
			if e != nil || !reflect.DeepEqual(b.Args, []any{c.want}) {
				t.Fatal(b, e)
			}
		})
	}
	for _, c := range []struct {
		path string
		p    any
	}{{"Hidden", v}, {"absent", v}, {"a[2]", map[string]any{"a": []int{1}}}, {"a", map[int]string{1: "x"}}, {"v", map[string]any{"v": uint64(math.MaxUint64)}}} {
		if _, e := query(t, "#{"+c.path+"}").Build("q", MySQL, c.p); e == nil {
			t.Fatalf("accepted %s", c.path)
		}
	}
}
func TestExpressionMatrix(t *testing.T) {
	b := map[string]any{"x": "a😀b", "m": map[string]int{"b": 2, "a": 1}, "xs": []int{1, 2}, "zero": int(0)}
	cases := map[string]any{"(1+2)*3": int64(9), "-9 / 2": int64(-4), "9%2": int64(1), "9007199254740993L > 9007199254740992": true, "0.1 + 0.2 == 0.3": false, "not zero and true": true, "true || (1/0)": true, "false ? 1/0 : 42": int64(42), "null ?: 8": int64(8), "x.length()": 4, "x.substring(1,3)": "😀", "x.lastIndexOf('b')": 3, "x.indexOf('b',1)": 3, "x.startsWith('b',3)": true, "'aba'.replace('a','c')": "cbc", "xs.contains(2)": true, "xs.containsAll({1,2})": true, "m.containsKey('bad')": false, "m.containsValue(2)": true, "m.values()[0]": 1, "m.entrySet()[0].getKey()": "a", "#{'a':3}.get('a')": int64(3)}
	cases["m.entrySet()[0].key"] = "a"
	cases["x[3]"] = "b"
	cases["'\\u4e2d\\u6587'"] = "中文"
	cases["'\\uD83D\\uDE00'"] = "😀"
	cases["a零+1"] = int64(4)
	b["a零"] = 3
	for input, want := range cases {
		t.Run(input, func(t *testing.T) {
			got, e := parseAndEval(input, b)
			if e != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("got %#v want %#v err %v", got, want, e)
			}
		})
	}
	for _, input := range []string{"1/0", "1%0", "x.charAt(1)", "x.startsWith()", "x.substring(-3)", "x.unknown()", "'unfinished", "(x", "x = 1", "x.getClass()"} {
		if _, err := parseAndEval(input, b); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
}
func TestDynamicNodes(t *testing.T) {
	for _, tc := range []struct {
		body string
		p    map[string]any
		want string
		args []any
	}{
		{`<where>ANDROID = 1</where>`, nil, "WHERE ANDROID = 1", nil}, {`<set>, a=#{a},</set>`, map[string]any{"a": 3}, "SET a=?", []any{int64(3)}},
		{`<trim prefix="(" suffix=")" prefixOverrides="OR ">OR a</trim>`, nil, "( a )", nil},
		{`<foreach collection="m" item="v" index="k" separator=",">#{k}=#{v}</foreach>`, map[string]any{"m": map[string]int{"b": 2, "a": 1}}, "?=? , ?=?", []any{"a", int64(1), "b", int64(2)}},
		{`<foreach collection="xs" item="row" separator=";"><foreach collection="row" item="v" separator=",">#{v}</foreach></foreach>`, map[string]any{"xs": [][]int{{1, 2}, {3}}}, "? , ? ; ?", []any{int64(1), int64(2), int64(3)}},
		{`<foreach collection="xs" item="v" open="(" close=")"><if test="false">ignored</if></foreach>`, map[string]any{"xs": []int{1}}, "( )", nil},
		{`<foreach collection="xs" item="v" open="(" close=")">#{v}</foreach>`, map[string]any{"xs": []int{}}, "", nil},
		{`<foreach collection="xs" item="v"><bind name="last" value="v"/></foreach>#{last}`, map[string]any{"xs": []int{1, 2}}, "?", []any{int64(2)}},
	} {
		b, e := query(t, tc.body).Build("q", MySQL, tc.p)
		if e != nil || b.SQL != tc.want || !reflect.DeepEqual(b.Args, tc.args) {
			t.Errorf("%s: got %#v %v", tc.body, b, e)
		}
	}
}

type counted struct{ n int }

func (c *counted) Value() (driver.Value, error) { c.n++; return []byte{65}, nil }
func TestBindingAndLiteral(t *testing.T) {
	for _, tc := range []struct {
		d    Dialect
		v    any
		want string
	}{{PostgreSQL, "a\\'b", `E'a\\''b'`}, {MySQL, "a\\b", "CONVERT(X'615c62' USING utf8mb4)"}, {SQLite, "a'b", "'a''b'"}, {SQLite, true, "1"}, {MySQL, false, "FALSE"}, {PostgreSQL, []byte{10}, "decode('0a','hex')"}, {SQLite, []byte{}, "X''"}, {MySQL, []byte(nil), "NULL"}, {MySQL, time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC), "'2020-01-02 00:00:00'"}, {SQLite, uint64(math.MaxInt64), "9223372036854775807"}} {
		b, e := query(t, "'? $1' #{v}").Build("q", tc.d, map[string]any{"v": tc.v})
		if e != nil {
			t.Fatal(e)
		}
		s, e := b.CompleteSQL()
		if e != nil || s != "'? $1' "+tc.want {
			t.Errorf("%q err=%v", s, e)
		}
	}
	c := &counted{}
	b, e := query(t, "#{v,jdbcType=binary}").Build("q", SQLite, map[string]any{"v": c})
	if e != nil {
		t.Fatal(e)
	}
	_, e = b.CompleteSQL()
	if e != nil || c.n != 1 || b.Parameters[0].JDBCType != "BINARY" {
		t.Fatal(b, e, c.n)
	}
	b, e = query(t, "#{v}").Build("q", SQLite, map[string]any{"v": "a\x00b"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = b.CompleteSQL(); !errors.Is(e, ErrLiteral) {
		t.Fatal(e)
	}
}
func TestRejectInvalidTemplates(t *testing.T) {
	for _, v := range []string{`<unknown/>`, `<if test="false"><if test="x.eval()"/></if>`, `<choose><otherwise/><when test="true"/></choose>`, `<if test="("/>`, `<bind value="3"/>`, `#{v,jdbcType=BOGUS}`, `#{v,numericScale=-1}`, `#{v,typeHandler=Custom}`, `<include refid="missing"/>`, `<selectKey order="INVALID"/>`} {
		s, e := LoadXMLString("<mapper namespace='m'><insert id='s'>" + v + "</insert></mapper>")
		if e == nil || s != nil {
			t.Errorf("accepted %s", v)
		}
	}
}
func TestConcurrentBuild(t *testing.T) {
	s := query(t, "#{param1.id} #{param2[0]}")
	var group sync.WaitGroup
	for i := range 40 {
		group.Go(func() {
			b, e := s.Build("q", PostgreSQL, map[string]int{"id": i}, []int{i})
			if e != nil || !reflect.DeepEqual(b.Args, []any{int64(i), int64(i)}) {
				t.Errorf("%d: %v %v", i, b, e)
			}
		})
	}
	group.Wait()
}
func FuzzMapper(f *testing.F) {
	f.Add(testMapperXML)
	f.Add("<mapper/>")
	f.Fuzz(func(t *testing.T, text string) {
		s, e := LoadXMLString(text)
		if e == nil {
			for info := range s.Statements() {
				b, e := s.Build(info.ID, SQLite, map[string]any{})
				if e == nil {
					_, _ = b.CompleteSQL()
				}
			}
		}
	})
}
func FuzzExpression(f *testing.F) {
	for _, x := range []string{"a.size()", "true || (1/0)", "'x'.substring(0)", "#{'a':1}", "a[0]", "0 ?: {}"} {
		f.Add(x)
	}
	f.Fuzz(func(t *testing.T, x string) { _, _ = parseAndEval(x, map[string]any{"a": []int{1}}) })
}
