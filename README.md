# mybatisxml

在 Go 中加载 MyBatis Mapper XML，按语句 ID 提取原始模板，或传入 Go 参数生成 SQL。执行查询时，将 `BoundSQL.SQL` 和 `BoundSQL.Args` 交给 `database/sql`。需要核对动态条件和实际参数时，调用 `CompleteSQL()` 查看完整 SQL。

## 快速开始

根模块使用 Go 1.27 和标准库。在自己的 Go 模块中安装：

```sh
go get github.com/gohapy/mybatisxml
```

下面的程序可直接保存为 `main.go`，运行 `go run main.go`。

```go
package main

import (
	"fmt"
	"log"

	"github.com/gohapy/mybatisxml"
)

func main() {
	const mapper = `<mapper namespace="orders">
  <select id="find">SELECT id FROM orders WHERE customer = #{name}</select>
</mapper>`
	stmts, err := mybatisxml.LoadXMLString(mapper)
	if err != nil {
		log.Fatal(err)
	}

	// 单个 Map 的键可以直接用作 XML 参数名。
	bound, err := stmts.Build("orders.find", mybatisxml.PostgreSQL, map[string]string{"name": "O'Reilly"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(bound.SQL)
	fmt.Println(bound.Args)

	// 完整 SQL 包含实际参数值，仅用于诊断或测试。
	full, err := bound.CompleteSQL()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(full)
}
```

输出：

```text
SELECT id FROM orders WHERE customer = $1
[O'Reilly]
SELECT id FROM orders WHERE customer = 'O''Reilly'
```

## 运行动态查询示例

在仓库根目录执行：

```sh
go run ./examples/basic
```

示例从内嵌 XML 加载 `orders.search`，传入客户实体和包含两个订单状态的 Map。`<where>` 生成查询条件，`<foreach>` 为每个状态生成一个占位符。程序依次打印 Mapper 原始内文、参数化 SQL、绑定参数和完整 SQL，无需数据库连接。[Go 程序](examples/basic/main.go) · [Mapper XML](examples/basic/orders.xml)

试着将 `statuses` 改为 `[]string{}` 再运行。`IN` 条件会消失，客户 ID 仍然绑定到 `$1`。

## 加载与查找语句

四种入口都返回 `(*StatementSet, error)`。可以在应用启动时加载一次，将 `stmts` 复用于后续查询。

| XML 来源 | 调用 |
| --- | --- |
| 字符串 | `mybatisxml.LoadXMLString(xmlText)` |
| 单个文件 | `mybatisxml.LoadXMLFile("examples/basic/orders.xml")` |
| 已打开的文件或其他 `io.Reader` | `mybatisxml.LoadReader(reader)` |
| 整个目录或内嵌文件系统 | `mybatisxml.LoadDirFS(os.DirFS("mappers"))` 或 `mybatisxml.LoadDirFS(embeddedFS)` |

`LoadDirFS` 递归加载扩展名为 `.xml` 的普通文件。多个 Mapper 需要跨文件引用 `<sql>` 片段时，在同一次加载中传入整个文件系统，并使用 `namespace.id` 作为跨命名空间的 `refid`。

| 从 `stmts` 获取的内容 | 调用 |
| --- | --- |
| 按全限定 ID 排序的语句元数据 | `for info := range stmts.Statements() { fmt.Println(info.ID, info.Kind) }` |
| 保留动态标签、include 和占位符的 XML 内文 | `stmts.Extract("orders.search")` |
| 应用参数和动态条件后的主语句 | `stmts.Build("orders.search", dialect, params...)` |
| 主语句中选中的取键子语句 | `stmts.BuildSelectKey(id, dialect, params...)` |

短 ID 仅在当前集合中唯一时可用。同名语句使用全限定 ID，例如 `orders.search`。

## 参数与 XML 路径

`Build` 和 `BuildSelectKey` 都接收 `params ...any`。下表中的参数均位于方言之后。

| Go 实参 | XML 中的写法 |
| --- | --- |
| 单个字符串键 Map | `#{status}` 读取键 `status` |
| 单个 struct 或其指针 | `#{ID}` 读取导出字段，`#{customer_id}` 读取其标签别名 |
| 多个实体、多个 Map、实体与 Map 混用 | `#{param1.customer_id}` 和 `#{param2.status}` 分别读取第一个和第二个参数 |
| 单个切片或数组 | 切片可用 `<foreach collection="list" ...>` 或 `collection="collection"`，数组使用 `collection="array"` |
| 嵌套结构体、指针、Map 和切片 | `#{param1.Address.City}`、`#{param2.filters.status}`、`#{param2.ids[0]}` |

字段可使用导出名，或 `db`、`mybatis`、`json` 标签声明的别名。多个实参按位置区分，字段或键同名时仍可分别访问。需要在 XML 中使用业务名称时，可以只传一个 Map，例如 `map[string]any{"customer": customer, "filter": filter}`，然后写 `#{customer.ID}`、`#{filter.status}`。

下面的查询使用两个实体和一个切片，分别通过 `param1`、`param2`、`param3` 访问。

```go
import (
	"fmt"

	"github.com/gohapy/mybatisxml"
)

type User struct {
	ID int64 `db:"user_id"`
}

type Query struct {
	Page int `json:"page"`
}

const mixedMapper = `<mapper namespace="orders">
  <select id="search">
    SELECT id FROM orders
    <where>
      user_id = #{param1.user_id}
      <if test="param2.page > 0">AND page = #{param2.page}</if>
      <foreach collection="param3" item="id" open="AND id IN (" separator="," close=")">#{id}</foreach>
    </where>
  </select>
</mapper>`

func buildMixed() (*mybatisxml.BoundSQL, error) {
	stmts, err := mybatisxml.LoadXMLString(mixedMapper)
	if err != nil {
		return nil, err
	}
	bound, err := stmts.Build(
		"orders.search",
		mybatisxml.MySQL,
		User{ID: 17},
		Query{Page: 2},
		[]int64{101, 102},
	)
	if err != nil {
		return nil, err
	}
	// bound.SQL 与 bound.Args 可以直接交给 database/sql。
	fmt.Println(bound.SQL, bound.Args)
	return bound, nil
}
```

## 动态 SQL 与数据库方言

- `<if>` 和 `<choose>/<when>/<otherwise>` 控制分支。`<where>`、`<set>`、`<trim>` 处理条件前缀或尾部分隔符。`<foreach>` 展开集合，`<bind>` 为表达式结果命名。
- `#{value}` 生成占位符并写入有序参数。`${value}` 将结果直接写入 SQL 文本，只适合应用自身控制的 SQL 片段。用户输入的查询值使用 `#{}` 绑定。
- `<sql>` 定义可复用片段，`<include>` 引用片段。`WithVariables(map[string]string{"table": "orders"})` 可在加载时为引用片段中的 `${table}` 提供静态值。局部变量可通过 `<include>` 内的 `<property>` 指定。
- 加载时传入 `mybatisxml.WithDatabaseID("postgresql")` 可选择匹配 `databaseId="postgresql"` 的定义，缺少匹配时使用通用定义。构建时的方言参数控制占位符样式，`mybatisxml.PostgreSQL` 使用 `$1, $2`，`mybatisxml.MySQL` 和 `mybatisxml.SQLite` 使用 `?`。
- 表达式支持 Mapper 常用的属性访问、比较、逻辑运算及部分字符串和集合方法。结果扫描、事务和连接管理由调用方负责。兼容范围见[详细设计](MYBATIS_XML_GO1.27_DETAILED_DESIGN.md)。

## 执行 SQL 与读取主键

查询使用 `db.QueryContext(ctx, bound.SQL, bound.Args...)`，写入使用 `db.ExecContext(ctx, bound.SQL, bound.Args...)`。应用选择并注册对应的数据库驱动。`bound.Parameters` 可用于查看各绑定位置的属性路径、JDBC 类型和来源位置。

以下 SQLite Mapper 将插入和读取主键放在同一个定义中：

```xml
<mapper namespace="orders">
  <insert id="add">
    INSERT INTO orders(name) VALUES (#{name})
    <selectKey keyProperty="id" resultType="long" order="AFTER">
      SELECT last_insert_rowid()
    </selectKey>
  </insert>
</mapper>
```

在已有的 `*sql.Tx` 中调用下面的函数，插入和读取主键就会使用同一连接。此处 XML 声明了 `AFTER`，由调用方先执行主句，再读取返回值。对于 `BEFORE`，先执行取键查询，将结果写入参数，再构建主句。

`BuildSelectKey` 只生成 `<selectKey>` 对应的 `BoundSQL`，不会执行查询，也不会自动把查询结果写回实体。主语句和取键语句的执行顺序、结果扫描及参数回写由调用方根据 `order` 处理。

```go
func insertOrder(ctx context.Context, tx *sql.Tx, stmts *mybatisxml.StatementSet, name string) (int64, error) {
	const id = "orders.add"
	bound, err := stmts.Build(id, mybatisxml.SQLite, map[string]string{"name": name})
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, bound.SQL, bound.Args...); err != nil {
		return 0, err
	}

	// BuildSelectKey 接收父语句 ID，Scan 将查询结果写入 Go 变量。
	key, err := stmts.BuildSelectKey(id, mybatisxml.SQLite)
	if err != nil {
		return 0, err
	}
	var orderID int64
	err = tx.QueryRowContext(ctx, key.SQL, key.Args...).Scan(&orderID)
	return orderID, err
}
```

## 错误定位与测试

可用 `errors.Is(err, mybatisxml.ErrNotFound)` 判断语句是否存在，或用 `errors.As` 取得阶段、语句 ID、XML 来源和参数路径：

```go
var detail *mybatisxml.Error
if errors.As(err, &detail) {
	// Error() 会组合已有的文件、行列、语句和阶段信息。
	log.Print(detail)
}
```

在仓库根目录执行 `go test ./...` 运行单元测试与 Go 示例。SQLite 的内存库测试可单独运行：

```sh
go -C integration test -run TestDatabase/sqlite -count=1 -v
```

更多真实数据库 CRUD 示例与 MyBatis 对照测试步骤见[集成测试代码](integration/database_test.go)和[兼容性测试说明](compat/README.md)。
