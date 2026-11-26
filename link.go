package mybatisxml

import (
	"fmt"
	"strings"
)

func linkParts(parts []nodePart, namespace string, variables map[string]string, fragments map[string]definition, stack []string) ([]nodePart, error) {
	result := make([]nodePart, 0, len(parts))
	for _, part := range parts {
		if part.child == nil {
			if len(stack) > 0 {
				part.text = substitute(part.text, variables)
			}
			result = append(result, part)
			continue
		}
		child := part.child

		if child.name == "include" {
			for attr := range child.attrs {
				if attr != "refid" {
					return nil, &Error{Stage: StageLink, Source: child.pos, Path: "include", Attribute: attr, Err: fmt.Errorf("unknown include attribute")}
				}
			}
			refid := substitute(child.attrs["refid"], variables)
			if strings.Contains(refid, "${") {
				return nil, &Error{Stage: StageLink, Source: child.pos, Err: fmt.Errorf("unresolved include refid %q", refid)}
			}
			if !strings.Contains(refid, ".") {
				refid = namespace + "." + refid
			}
			fragment, ok := fragments[refid]
			if !ok {
				return nil, &Error{Stage: StageLink, Source: child.pos, Err: fmt.Errorf("include %q not found", refid)}
			}
			for _, previous := range stack {
				if previous == refid {
					return nil, &Error{Stage: StageLink, Source: child.pos, Err: fmt.Errorf("include cycle: %s", strings.Join(append(stack, refid), " -> "))}
				}
			}
			local := cloneStringMap(variables)
			seen := map[string]bool{}
			for _, property := range child.children {
				if property.name != "property" {
					return nil, &Error{Stage: StageLink, Source: property.pos, Err: fmt.Errorf("include accepts property children only")}
				}
				for attr := range property.attrs {
					if attr != "name" && attr != "value" {
						return nil, &Error{Stage: StageLink, Source: property.pos, Path: "property", Attribute: attr, Err: fmt.Errorf("unknown include property attribute")}
					}
				}
				name, value := property.attrs["name"], property.attrs["value"]
				if name == "" {
					return nil, &Error{Stage: StageLink, Source: property.pos, Err: fmt.Errorf("include property name is required")}
				}
				if seen[name] {
					return nil, &Error{Stage: StageLink, Source: property.pos, Err: fmt.Errorf("duplicate include property %q", name)}
				}
				seen[name] = true
				local[name] = substitute(value, variables)
			}
			expanded, err := linkParts(fragment.node.parts, fragment.namespace, local, fragments, append(stack, refid))
			if err != nil {
				return nil, err
			}
			result = append(result, expanded...)
			continue
		}
		copied := *child
		copyNode := &copied
		copyNode.attrs = cloneStringMap(child.attrs)
		for key, value := range copyNode.attrs {
			if len(stack) > 0 {
				copyNode.attrs[key] = substitute(value, variables)
			}
		}

		linked, err := linkParts(copyNode.parts, namespace, variables, fragments, stack)
		if err != nil {
			return nil, err
		}
		copyNode.parts = linked
		copyNode.children = nil
		for _, item := range linked {
			if item.child != nil {
				copyNode.children = append(copyNode.children, item.child)
			}
		}
		result = append(result, nodePart{child: copyNode})
	}
	return result, nil
}

func substitute(text string, variables map[string]string) string {
	var out strings.Builder
	for {
		start := strings.Index(text, "${")
		if start < 0 {
			break
		}
		end := strings.IndexByte(text[start+2:], '}')
		if end < 0 {
			break
		}
		end += start + 2
		out.WriteString(text[:start])
		if val, ok := variables[text[start+2:end]]; ok {
			out.WriteString(val)
		} else {
			out.WriteString(text[start : end+1])
		}
		text = text[end+1:]
	}
	out.WriteString(text)
	return out.String()
}
