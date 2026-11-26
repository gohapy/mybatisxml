package mybatisxml_test

import (
	"fmt"
	"github.com/gohapy/mybatisxml"
)

func ExampleStatementSet_Build() {
	const mapper = `<mapper namespace="sales.OrderMapper"><select id="search">SELECT id FROM orders WHERE customer_id = #{param1.id} AND status = #{param2.status}</select></mapper>`
	stmts, err := mybatisxml.LoadXMLString(mapper)
	if err != nil {
		panic(err)
	}
	// 用标签读取实体 ID，第二个实参直接按 Map 键读取。
	customer := struct {
		ID int64 `db:"id"`
	}{ID: 17}
	filter := map[string]any{"status": "O'Reilly"}
	b, err := stmts.Build("sales.OrderMapper.search", mybatisxml.PostgreSQL, customer, filter)
	if err != nil {
		panic(err)
	}
	fmt.Println(b.SQL)
	fmt.Println(b.Args)
	// 完整 SQL 供调试时核对值，执行查询应传入 b.SQL 和 b.Args。
	sql, err := b.CompleteSQL()
	if err != nil {
		panic(err)
	}
	fmt.Println(sql)
	// Output:
	// SELECT id FROM orders WHERE customer_id = $1 AND status = $2
	// [17 O'Reilly]
	// SELECT id FROM orders WHERE customer_id = 17 AND status = 'O''Reilly'
}
