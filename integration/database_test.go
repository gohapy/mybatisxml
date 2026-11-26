package integration_test

import (
	"database/sql"
	"fmt"
	_ "github.com/go-sql-driver/mysql"
	"github.com/gohapy/mybatisxml"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
	"os"
	"slices"
	"testing"
)

// 在同一个事务和连接上执行 CRUD 与 selectKey。临时表随连接关闭而释放。
func TestDatabase(t *testing.T) {
	for _, tt := range []struct {
		driver, dsn, key, ddl string
		dialect               mybatisxml.Dialect
	}{
		{"sqlite", ":memory:", "SELECT last_insert_rowid()", "INTEGER PRIMARY KEY", mybatisxml.SQLite},
		{"pgx", os.Getenv("MYBATISXML_POSTGRES_DSN"), "SELECT lastval()", "BIGSERIAL PRIMARY KEY", mybatisxml.PostgreSQL},
		{"mysql", os.Getenv("MYBATISXML_MYSQL_DSN"), "SELECT LAST_INSERT_ID()", "BIGINT AUTO_INCREMENT PRIMARY KEY", mybatisxml.MySQL},
	} {
		t.Run(tt.driver, func(t *testing.T) {
			if tt.dsn == "" {
				t.Skip("未配置测试数据库 DSN")
			}
			db, e := sql.Open(tt.driver, tt.dsn)
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			tx, e := db.Begin()
			if e != nil {
				t.Fatal(e)
			}
			defer tx.Rollback()
			if _, e = tx.Exec("CREATE TEMPORARY TABLE orders(id " + tt.ddl + ", name VARCHAR(100))"); e != nil {
				t.Fatal(e)
			}
			stmts, e := mybatisxml.LoadXMLString(fmt.Sprintf(`<mapper namespace="orders"><insert id="add">INSERT INTO orders(name) VALUES(#{name})<selectKey>%s</selectKey></insert><select id="get">SELECT name FROM orders WHERE id=#{id}</select><update id="edit">UPDATE orders <set><if test="name != null">name=#{name},</if></set> WHERE id=#{id}</update><delete id="del">DELETE FROM orders WHERE id=#{id}</delete></mapper>`, tt.key))
			if e != nil {
				t.Fatal(e)
			}
			// 用固定的测试字符串对照数据库参数编码与完整 SQL 的字面量编码。
			lit, err := mybatisxml.LoadXMLString(`<mapper namespace="literal"><select id="value">SELECT #{v}</select></mapper>`)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"O'Reilly", "引号'与反斜线\\", "第一行\n第二行"} {
				bound, err := lit.Build("value", tt.dialect, map[string]any{"v": want})
				if err != nil {
					t.Fatal(err)
				}
				full, err := bound.CompleteSQL()
				if err != nil {
					t.Fatal(err)
				}
				var prepared, diagnostic string
				if err := tx.QueryRow(bound.SQL, bound.Args...).Scan(&prepared); err != nil {
					t.Fatal(err)
				}
				if err := tx.QueryRow(full).Scan(&diagnostic); err != nil {
					t.Fatal(err)
				}
				if prepared != want || diagnostic != want {
					t.Fatalf("绑定值 %q，完整 SQL 值 %q，期望 %q", prepared, diagnostic, want)
				}
			}
			// 在真实数据库中验证关键字分隔符，结果同时覆盖平面键与嵌套路径的区别。
			union, err := mybatisxml.LoadXMLString(`<mapper namespace="audit"><select id="q"><foreach collection="ids" item="id" separator="UNION ALL">SELECT 0 + #{id} + #{user.id}</foreach> ORDER BY 1</select></mapper>`)
			if err != nil {
				t.Fatal(err)
			}
			bound, err := union.Build("q", tt.dialect, map[string]any{"ids": []int{1, 2}, "user.id": 99, "user": map[string]int{"id": 7}})
			if err != nil {
				t.Fatal(err)
			}
			rows, err := tx.Query(bound.SQL, bound.Args...)
			if err != nil {
				t.Fatal(err)
			}
			var got []int
			for rows.Next() {
				var n int
				if err := rows.Scan(&n); err != nil {
					t.Fatal(err)
				}
				got = append(got, n)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			rows.Close()
			if !slices.Equal(got, []int{8, 9}) {
				t.Fatal(got)
			}
			p := map[string]any{"name": "O'Reilly"}
			build := func(id string) *mybatisxml.BoundSQL {
				t.Helper()
				b, e := stmts.Build(id, tt.dialect, p)
				if e != nil {
					t.Fatal(e)
				}
				return b
			}
			exec := func(id string) {
				t.Helper()
				b := build(id)
				r, e := tx.Exec(b.SQL, b.Args...)
				if e != nil {
					t.Fatal(e)
				}
				if n, e := r.RowsAffected(); e != nil || n != 1 {
					t.Fatalf("affected=%d err=%v", n, e)
				}
			}
			exec("add")
			key, e := stmts.BuildSelectKey("add", tt.dialect)
			if e != nil {
				t.Fatal(e)
			}
			var id int64
			if e = tx.QueryRow(key.SQL, key.Args...).Scan(&id); e != nil {
				t.Fatal(e)
			}
			p["id"] = id
			read := func(want string) {
				b := build("get")
				var s string
				if e := tx.QueryRow(b.SQL, b.Args...).Scan(&s); e != nil || s != want {
					t.Fatalf("value=%q err=%v", s, e)
				}
			}
			read("O'Reilly")
			p["name"] = "更新"
			exec("edit")
			read("更新")
			exec("del")
			b := build("get")
			if e = tx.QueryRow(b.SQL, b.Args...).Scan(new(string)); e != sql.ErrNoRows {
				t.Fatalf("删除后查询: %v", e)
			}
		})
	}
}
