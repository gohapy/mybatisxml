package mybatisxml

import "fmt"

type collectionExpr struct {
	isMap        bool
	keys, values []expr
}

// 列表使用 {a,b}，Map 使用 #{'key':value}，每次求值单独创建集合。
func (p *exprParser) collection(isMap bool) (expr, error) {
	if isMap && !p.accept("{", "") {
		return nil, fmt.Errorf("expected map literal")
	}
	c := collectionExpr{isMap: isMap}
	if p.accept("}", "") {
		return p.postfix(c)
	}
	for {
		v, err := p.parse(0)
		if err != nil {
			return nil, err
		}
		if isMap {
			if !p.accept(":", "") {
				return nil, fmt.Errorf("expected map key separator")
			}
			c.keys = append(c.keys, v)
			v, err = p.parse(0)
			if err != nil {
				return nil, err
			}
		}
		c.values = append(c.values, v)
		if p.accept("}", "") {
			return p.postfix(c)
		}
		if !p.accept(",", "") {
			return nil, fmt.Errorf("missing collection separator")
		}
	}
}
func (c collectionExpr) eval(b map[string]any) (any, error) {
	values := make([]any, len(c.values))
	m := map[string]any{}
	for i, expression := range c.values {
		v, err := expression.eval(b)
		if err != nil {
			return nil, err
		}
		if c.isMap {
			k, err := c.keys[i].eval(b)
			if err != nil {
				return nil, err
			}
			s, ok := k.(string)
			if !ok {
				return nil, fmt.Errorf("expected string map key")
			}
			m[s] = v
		} else {
			values[i] = v
		}
	}
	if c.isMap {
		return m, nil
	}
	return values, nil
}
