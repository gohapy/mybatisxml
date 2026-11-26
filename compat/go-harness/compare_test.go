package compat_test

import (
	"encoding/base64"
	"fmt"
	"github.com/gohapy/mybatisxml"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestMyBatisOracle(t *testing.T) {
	home, e := os.UserHomeDir()
	if e != nil {
		t.Fatal(e)
	}
	jar := os.Getenv("MYBATIS_JAR")
	if jar == "" {
		jar = filepath.Join(home, ".m2", "repository", "org", "mybatis", "mybatis", "3.5.19", "mybatis-3.5.19.jar")
	}
	const fixture = "../fixtures/orders.xml"
	output, e := exec.Command("java", "-cp", jar, "../java-oracle/src/test/java/Compare.java", fixture).CombinedOutput()
	if e != nil {
		t.Fatalf("Java oracle: %v\n%s", e, output)
	}
	data := strings.Split(strings.ReplaceAll(string(output), "\r\n", "\n"), "\n")
	type customer struct {
		ID int `db:"id"`
	}
	cases := []struct {
		id     string
		params []any
	}{
		{"query", []any{map[string]any{"status": "O'Reilly", "ids": []int{31, 45}}}},
		{"query", []any{map[string]any{"status": nil, "ids": []int{}}}},
		{"bean", []any{customer{17}}},
		{"multi", []any{customer{17}, "open"}},
		{"nested", []any{map[string]any{"user.id": 99, "user": map[string]int{"id": 7}}}},
		{"union", []any{map[string]any{"ids": []int{11, 22}}}},
		{"trim", []any{map[string]any{"status": "done", "id": 7}}},
	}
	if len(data) != len(cases)*2+1 {
		t.Fatalf("unexpected oracle output %q", data)
	}
	stmts, e := mybatisxml.LoadXMLFile(fixture)
	if e != nil {
		t.Fatal(e)
	}
	// 此 fixture 的 SQL 常量均不含空格。逐 token 比较以容许两端排版差异。
	tokens := regexp.MustCompile("[a-zA-Z_0-9]+|[^[:space:]]")
	for i, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			b, e := stmts.Build("orders."+tc.id, mybatisxml.MySQL, tc.params...)
			if e != nil {
				t.Fatal(e)
			}
			sql, e := base64.StdEncoding.DecodeString(data[2*i])
			if e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(tokens.FindAllString(string(sql), -1), tokens.FindAllString(b.SQL, -1)) {
				t.Fatalf("MyBatis: %s\nGo: %s", sql, b.SQL)
			}
			var values []string
			for j, v := range b.Args {
				m := b.Parameters[j]
				values = append(values, fmt.Sprint(v)+"|"+m.JDBCType+"|"+m.Mode)
			}
			if strings.Join(values, ";") != data[2*i+1] {
				t.Fatalf("metadata/args %v vs %s", values, data[2*i+1])
			}
		})
	}
}
