package mybatisxml

import (
	"errors"
	"io"
	"strings"
	"testing"
)

const testMapperXML = `<mapper namespace="sales.OrderMapper">
  <sql id="columns">id, customer_id, status</sql>
  <sql id="searchBody">
    SELECT <include refid="columns"/> FROM orders
    <where>
      AND customer_id = #{customer.customerID}
      <if test="filter.status != null and filter.status != ''">
        AND status = #{filter.status}
      </if>
      <choose>
        <when test="filter.ids != null and filter.ids.size() > 0">
          AND id IN
          <foreach collection="filter.ids" item="id" open="(" separator="," close=")">#{id}</foreach>
        </when>
        <otherwise>AND 1 = 0</otherwise>
      </choose>
    </where>
    ORDER BY id
  </sql>
  <select id="search"><bind name="customer" value="param1"/><bind name="filter" value="param2"/><include refid="searchBody"/></select>
  <select id="searchNamed"><include refid="searchBody"/></select>
  <insert id="insertOrder">
    INSERT INTO orders (customer_id) VALUES (#{customerID})
    <selectKey order="AFTER">SELECT LAST_INSERT_ID()</selectKey>
  </insert>
</mapper>`

type testCustomer struct {
	ID int64 `db:"customerID"`
}
type testFilter struct {
	Status string  `mybatis:"status"`
	IDs    []int64 `json:"ids"`
}

func TestBuildMixedParameters(t *testing.T) {
	stmts, err := LoadXMLString(testMapperXML)
	if err != nil {
		t.Fatal(err)
	}
	customer := &testCustomer{ID: 17}
	filter := map[string]any{"status": "O'Reilly", "ids": []int64{31, 45}}
	bound, err := stmts.Build("sales.OrderMapper.search", PostgreSQL, customer, filter)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(strings.Fields(bound.SQL), " ") != "SELECT id, customer_id, status FROM orders WHERE customer_id = $1 AND status = $2 AND id IN ( $3 , $4 ) ORDER BY id" {
		t.Fatalf("SQL = %q", bound.SQL)
	}
	if len(bound.Args) != 4 || bound.Args[0] != int64(17) || bound.Args[1] != "O'Reilly" || bound.Args[2] != int64(31) || bound.Args[3] != int64(45) {
		t.Fatalf("Args = %#v", bound.Args)
	}
	complete, err := bound.CompleteSQL()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(strings.Fields(complete), " ") != "SELECT id, customer_id, status FROM orders WHERE customer_id = 17 AND status = 'O''Reilly' AND id IN ( 31 , 45 ) ORDER BY id" {
		t.Fatalf("complete = %q", complete)
	}
}

func TestLoadEntrypoints(t *testing.T) {
	for name, load := range map[string]func() (*StatementSet, error){
		"string": func() (*StatementSet, error) { return LoadXMLString(testMapperXML) },
		"reader": func() (*StatementSet, error) { return LoadReader(strings.NewReader(testMapperXML)) },
	} {
		stmts, err := load()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := stmts.Extract("search"); err != nil {
			t.Fatalf("%s Extract: %v", name, err)
		}
	}
	if _, err := LoadReader(errorReader{}); err == nil {
		t.Fatal("expected reader error")
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, errors.New("reader failed") }

func TestSelectKey(t *testing.T) {
	stmts, err := LoadXMLString(testMapperXML)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := stmts.BuildSelectKey("insertOrder", MySQL, map[string]any{"customerID": 7})
	if err != nil {
		t.Fatal(err)
	}
	if bound.SQL != "SELECT LAST_INSERT_ID()" {
		t.Fatalf("SQL = %q", bound.SQL)
	}
	if _, err := stmts.BuildSelectKey("search", MySQL); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestStructTagsAndCollection(t *testing.T) {
	xmlText := `<mapper namespace="demo"><select id="q">SELECT <foreach collection="items" item="item" separator=",">#{item.sku}</foreach></select></mapper>`
	stmts, err := LoadXMLString(xmlText)
	if err != nil {
		t.Fatal(err)
	}
	value := struct {
		Items []struct {
			SKU string `db:"sku"`
		} `json:"items"`
	}{Items: []struct {
		SKU string `db:"sku"`
	}{{"A"}, {"B"}}}
	bound, err := stmts.Build("demo.q", SQLite, value)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(strings.Fields(bound.SQL), " ") != "SELECT ? , ?" || len(bound.Args) != 2 || bound.Args[0] != "A" || bound.Args[1] != "B" {
		t.Fatalf("bound = %#v", bound)
	}
}

func TestDialectAndInvalidInput(t *testing.T) {
	stmts, err := LoadXMLString(`<mapper namespace="demo"><select id="q">SELECT #{value}</select></mapper>`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stmts.Build("demo.q", Dialect("bad"), 1); !errors.Is(err, ErrInvalidDialect) {
		t.Fatalf("err = %v", err)
	}
	if _, err := stmts.Build("missing", MySQL); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if _, err := LoadReader(io.LimitReader(strings.NewReader("<mapper"), 10)); err == nil {
		t.Fatal("expected XML error")
	}
}
