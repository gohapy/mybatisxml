// 运行 go run ./examples/basic，查看同一条订单查询的模板、绑定参数与完整 SQL。
package main

import (
	"embed"
	"fmt"
	"log"

	"github.com/gohapy/mybatisxml"
)

// 将 Mapper 随程序打包，运行时无需指定 XML 文件路径。
//
//go:embed orders.xml
var mappers embed.FS

type customer struct {
	ID int64 `db:"customer_id"`
}

func main() {
	stmts, err := mybatisxml.LoadDirFS(mappers)
	if err != nil {
		log.Fatal(err)
	}

	const id = "orders.search"
	template, err := stmts.Extract(id)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Mapper 模板：", template)

	// XML 用 param1 读取实体字段，用 param2 读取 Map 中的状态列表。
	filter := map[string]any{"statuses": []string{"待付款", "已发货"}}
	bound, err := stmts.Build(id, mybatisxml.PostgreSQL, customer{ID: 17}, filter)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("参数化 SQL：", bound.SQL)
	fmt.Println("绑定参数：", bound.Args)

	// 示例使用固定数据。完整 SQL 包含实际参数值，仅用于诊断。
	full, err := bound.CompleteSQL()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("完整 SQL：", full)
}
