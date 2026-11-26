package mybatisxml

import (
	"io"
	"io/fs"
	"iter"
)

// Dialect 表示 SQL 占位符方言。
type Dialect string

const (
	PostgreSQL Dialect = "postgresql"
	MySQL      Dialect = "mysql"
	SQLite     Dialect = "sqlite"
)

// StatementKind 表示 Mapper 语句类型。
type StatementKind string

const (
	Select StatementKind = "select"
	Insert StatementKind = "insert"
	Update StatementKind = "update"
	Delete StatementKind = "delete"
)

// SourcePos 保存 XML 来源位置。
type SourcePos struct {
	File   string
	Offset int64
	Line   int
	Column int
}

// Option 配置 XML 加载行为。
type Option func(*loadOptions)

// WithDatabaseID 选择指定 databaseId 的语句变体。
func WithDatabaseID(id string) Option {
	return func(o *loadOptions) { o.databaseID = id }
}

// WithVariables 提供 include 的静态变量。调用时会复制输入 Map。
func WithVariables(values map[string]string) Option {
	snapshot := cloneStringMap(values)
	return func(o *loadOptions) { o.variables = snapshot }
}

// StatementInfo 描述一个已加载语句。
type StatementInfo struct {
	ID         string
	Kind       StatementKind
	DatabaseID string
	Source     SourcePos
	Attributes map[string]string
	SelectKey  *SelectKeyInfo
}

// SelectKeyInfo 描述语句中的 selectKey 元数据。
type SelectKeyInfo struct {
	Order         string
	KeyProperty   string
	KeyColumn     string
	ResultType    string
	StatementType string
	DatabaseID    string
	Source        SourcePos
}

// Parameter 描述一个 #{...} 参数。
type Parameter struct {
	Property     string
	JavaType     string
	JDBCType     string
	NumericScale *int
	Mode         string
	ResultMap    string
	JDBCTypeName string
	TypeHandler  string
	Source       SourcePos
}

// BoundSQL 是 Build 生成的参数化 SQL 和参数。
type BoundSQL struct {
	SQL         string
	Args        []any
	Parameters  []Parameter
	Dialect     Dialect
	StatementID string
	spans       []bindSpan
}

// CompleteSQL 将绑定值写入 SQL 文本，仅用于诊断和测试。
func (b *BoundSQL) CompleteSQL() (string, error) {
	return completeSQL(b)
}

// StatementSet 保存加载完成的 Mapper 语句。
type StatementSet struct {
	statements map[string]*statementPlan
	short      map[string][]string
	databaseID string
}

// Statements 按全限定 ID 升序返回语句清单。
func (s *StatementSet) Statements() iter.Seq[StatementInfo] {
	return func(yield func(StatementInfo) bool) {
		ids := sortedKeys(s.statements)
		for _, id := range ids {
			info := s.statements[id].info
			info.Attributes = cloneStringMap(info.Attributes)
			if info.SelectKey != nil {
				copyKey := *info.SelectKey
				info.SelectKey = &copyKey
			}
			if !yield(info) {
				return
			}
		}
	}
}

// LoadXMLString 从字符串加载 Mapper XML。
func LoadXMLString(xmlText string, opts ...Option) (*StatementSet, error) {
	return loadBytes("<string>", []byte(xmlText), opts...)
}

// LoadXMLFile 从文件加载 Mapper XML。
func LoadXMLFile(path string, opts ...Option) (*StatementSet, error) {
	return loadFile(path, opts...)
}

// LoadReader 从 Reader 读取并加载 Mapper XML。
func LoadReader(r io.Reader, opts ...Option) (*StatementSet, error) {
	return loadReader("<reader>", r, opts...)
}

// LoadDirFS 递归加载 fs.FS 中的全部 XML 文件。
func LoadDirFS(source fs.FS, opts ...Option) (*StatementSet, error) {
	return loadDir(source, opts...)
}
