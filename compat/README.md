# MyBatis 兼容性与数据库验收

从仓库根目录运行以下命令。根包使用 Go 1.27 和标准库，数据库驱动由 `integration/go.mod` 管理。

```sh
go test -count=1 -cover ./...
go test -race -count=1 ./...
go vet ./...
go test -run '^$' -fuzz '^FuzzMapper$' -fuzztime 15s
go test -run '^$' -fuzz '^FuzzExpression$' -fuzztime 15s
go -C compat/go-harness test -count=1 -v ./...
go -C integration test -count=1 -v ./...
```

**MyBatis 对照。** 安装支持 Java 源文件直接运行的 JDK（本次使用 JDK 21）。测试默认从用户 Maven 仓库读取 `org.mybatis:mybatis:3.5.19`，也可用 `MYBATIS_JAR` 指定该版本的 JAR。Java 和 Go 读取同一个 `fixtures/orders.xml`，逐项对照分支产生的 SQL、绑定值、JDBC 类型和参数模式。

**真实数据库。** SQLite 在内存中运行。通过 `MYBATISXML_POSTGRES_DSN` 或 `MYBATISXML_MYSQL_DSN` 指定测试数据库连接，测试在同一个事务中使用临时表，完成写入、取主键、查询、更新和删除。未设置连接的后端会在详细测试输出中标为跳过。

**调用示例。** `go test -run ExampleStatementSet_Build -v` 执行实体与 Map 混用的示例，并核对参数化 SQL、有序参数和完整 SQL。
