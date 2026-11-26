// Package mybatisxml 解析 MyBatis Mapper XML，并在调用时生成参数化 SQL。
//
// 生成 SQL 时应使用 BoundSQL.SQL 和 BoundSQL.Args。CompleteSQL 只用于诊断、
// 测试和日志，可能包含真实业务值。
package mybatisxml
