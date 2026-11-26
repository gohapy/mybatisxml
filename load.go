package mybatisxml

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type loadOptions struct {
	databaseID string
	variables  map[string]string
}
type sourceXML struct {
	name string
	data []byte
}
type definition struct {
	id, databaseID, namespace string
	node                      *node
	source                    SourcePos
}
type statementPlan struct {
	info           StatementInfo
	parts          []nodePart
	selectKeyParts []nodePart
	raw            string
}

func defaultOptions(opts ...Option) (loadOptions, error) {
	result := loadOptions{variables: map[string]string{}}
	for _, option := range opts {
		if option == nil {
			return loadOptions{}, ErrInvalidOption
		}
		option(&result)
	}
	return result, nil
}

func loadFile(path string, opts ...Option) (*StatementSet, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &Error{Stage: StageLoad, Source: SourcePos{File: path}, Err: err}
	}
	return loadSources([]sourceXML{{name: filepath.Clean(path), data: data}}, opts...)
}

func loadReader(name string, r io.Reader, opts ...Option) (*StatementSet, error) {
	if r == nil {
		return nil, &Error{Stage: StageLoad, Err: fmt.Errorf("nil Reader")}
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, &Error{Stage: StageLoad, Source: SourcePos{File: name}, Err: err}
	}
	return loadBytes(name, data, opts...)
}

func loadBytes(name string, data []byte, opts ...Option) (*StatementSet, error) {
	return loadSources([]sourceXML{{name: name, data: data}}, opts...)
}

func loadDir(source fs.FS, opts ...Option) (*StatementSet, error) {
	if source == nil {
		return nil, &Error{Stage: StageLoad, Err: fmt.Errorf("nil filesystem")}
	}
	var files []string
	err := fs.WalkDir(source, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() && filepath.Ext(path) == ".xml" {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, &Error{Stage: StageLoad, Err: err}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, &Error{Stage: StageLoad, Err: fmt.Errorf("no XML files found")}
	}
	sources := make([]sourceXML, 0, len(files))
	for _, path := range files {
		data, err := fs.ReadFile(source, path)
		if err != nil {
			return nil, &Error{Stage: StageLoad, Source: SourcePos{File: path}, Err: err}
		}
		sources = append(sources, sourceXML{name: path, data: data})
	}
	return loadSources(sources, opts...)
}

func loadSources(sources []sourceXML, opts ...Option) (*StatementSet, error) {
	options, err := defaultOptions(opts...)
	if err != nil {
		return nil, err
	}
	var statements []definition
	var fragments []definition
	for _, source := range sources {
		doc, err := parseXML(source.name, source.data)
		if err != nil {
			return nil, err
		}
		for attr := range doc.root.attrs {
			if attr != "namespace" {
				return nil, &Error{Stage: StageParse, Source: doc.root.pos, Attribute: attr, Err: fmt.Errorf("unknown mapper attribute")}
			}
		}
		namespace := doc.root.attrs["namespace"]
		if namespace == "" {
			return nil, &Error{Stage: StageParse, Source: doc.root.pos, Err: fmt.Errorf("mapper namespace is required")}
		}
		for _, child := range doc.root.children {
			if child.name == "sql" {
				for attr := range child.attrs {
					if attr != "id" && attr != "databaseId" {
						return nil, &Error{Stage: StageParse, Source: child.pos, Path: "sql", Attribute: attr, Err: fmt.Errorf("unknown sql attribute")}
					}
				}
				id := child.attrs["id"]
				if id == "" {
					return nil, &Error{Stage: StageParse, Source: child.pos, Err: fmt.Errorf("sql id is required")}
				}
				fragments = append(fragments, definition{id: namespace + "." + id, databaseID: child.attrs["databaseId"], namespace: namespace, node: child, source: child.pos})
				continue
			}
			if !isStatementTag(child.name) {
				if !wordIn("resultMap cache cache-ref parameterMap", child.name) {
					return nil, &Error{Stage: StageParse, Source: child.pos, Err: fmt.Errorf("%w: <%s>", ErrUnsupported, child.name)}
				}
				continue
			}
			id := child.attrs["id"]
			if id == "" {
				return nil, &Error{Stage: StageParse, Source: child.pos, Err: fmt.Errorf("statement id is required")}
			}
			statements = append(statements, definition{id: namespace + "." + id, databaseID: child.attrs["databaseId"], namespace: namespace, node: child, source: child.pos})
		}
	}
	selectedFragments, err := selectDefinitions(fragments, options.databaseID)
	if err != nil {
		return nil, err
	}
	fragmentMap := make(map[string]definition, len(selectedFragments))
	for _, item := range selectedFragments {
		fragmentMap[item.id] = item
	}
	selectedStatements, err := selectDefinitions(statements, options.databaseID)
	if err != nil {
		return nil, err
	}
	result := &StatementSet{statements: map[string]*statementPlan{}, short: map[string][]string{}, databaseID: options.databaseID}
	for _, item := range selectedStatements {
		linked, err := linkParts(item.node.parts, item.namespace, options.variables, fragmentMap, nil)
		if err != nil {
			if e, ok := err.(*Error); ok {
				e.StatementID = item.id
			}
			return nil, err
		}
		plan, err := compilePlan(item, linked, options.databaseID)
		if err != nil {
			return nil, err
		}
		result.statements[item.id] = plan
		short := item.id[strings.LastIndexByte(item.id, '.')+1:]
		result.short[short] = append(result.short[short], item.id)
	}
	return result, nil
}

func selectDefinitions(defs []definition, databaseID string) ([]definition, error) {
	grouped := map[string][]definition{}
	for _, item := range defs {
		grouped[item.id] = append(grouped[item.id], item)
	}
	ids := sortedKeys(grouped)
	result := make([]definition, 0, len(ids))
	for _, id := range ids {
		var matched, generic []definition
		for _, item := range grouped[id] {
			if item.databaseID == databaseID && databaseID != "" {
				matched = append(matched, item)
			}
			if item.databaseID == "" {
				generic = append(generic, item)
			}
		}
		if len(matched) > 1 || (len(matched) == 0 && len(generic) > 1) {
			return nil, &Error{Stage: StageLink, StatementID: id, Source: grouped[id][0].source, Err: fmt.Errorf("duplicate definition: %v", grouped[id][1].source)}
		}
		if len(matched) == 1 {
			result = append(result, matched[0])
		} else if len(generic) == 1 {
			result = append(result, generic[0])
		}
	}
	return result, nil
}

func statementInfo(item definition) StatementInfo {
	attrs := cloneStringMap(item.node.attrs)
	delete(attrs, "id")
	delete(attrs, "databaseId")
	info := StatementInfo{ID: item.id, Kind: StatementKind(item.node.name), DatabaseID: item.databaseID, Source: item.source, Attributes: attrs}
	return info
}

func isStatementTag(name string) bool {
	switch name {
	case "select", "insert", "update", "delete":
		return true
	default:
		return false
	}
}

func sortedKeys[T any](values map[string]T) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
func cloneStringMap(values map[string]string) map[string]string {
	result := make(map[string]string, len(values))
	for k, v := range values {
		result[k] = v
	}
	return result
}
