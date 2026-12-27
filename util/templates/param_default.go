package templates

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"go.yaml.in/yaml/v4"
)

// defaultSuffix names the additional template value of a param with plugin default, e.g. `maxacpower:default`
const defaultSuffix = ":default"

// UnmarshalYAML accepts a plugin config as `default`
func (p *Param) UnmarshalYAML(node *yaml.Node) error {
	type plain Param

	n := *node
	n.Content = nil

	var from map[string]any
	for i := 0; i+1 < len(node.Content); i += 2 {
		if k, v := node.Content[i], node.Content[i+1]; k.Value == "default" && v.Kind == yaml.MappingNode {
			if err := v.Decode(&from); err != nil {
				return err
			}
			continue
		}
		n.Content = append(n.Content, node.Content[i], node.Content[i+1])
	}

	if err := n.Load((*plain)(p), yaml.WithKnownFields()); err != nil {
		return fmt.Errorf("line %d: %w", node.Line, err)
	}

	if from != nil {
		if p.Service != "" {
			return fmt.Errorf("line %d: param %s: plugin default and service are mutually exclusive", node.Line, p.Name)
		}
		p.DefaultFrom = from
		p.Fallback = true // the ui shows the device value
	}

	return nil
}

var (
	actionRegex = regexp.MustCompile(`{{.*?}}`)
	fieldRegex  = regexp.MustCompile(`\.(\w+)`)
	// a scalar that is a single action, quoted by yaml
	quotedActionRegex = regexp.MustCompile(`'({{[^{}']*}})'`)
)

// resolveDefaultRequires determines the required params each plugin default depends on
func (t *Template) resolveDefaultRequires() error {
	for i := range t.Params {
		p := &t.Params[i]
		if p.DefaultFrom == nil {
			continue
		}

		b, err := yaml.Marshal(p.DefaultFrom)
		if err != nil {
			return err
		}

		p.Requires = nil
		if t.impliesConnection(p) {
			p.Requires = append(p.Requires, ParamModbus)
		}

		for _, action := range actionRegex.FindAllString(string(b), -1) {
			for _, m := range fieldRegex.FindAllStringSubmatch(action, -1) {
				if j, dep := t.ParamByName(m[1]); j >= 0 && dep.IsRequired() && !slices.Contains(p.Requires, dep.Name) {
					p.Requires = append(p.Requires, dep.Name)
				}
			}
		}
	}

	return nil
}

// impliesConnection returns if the device connection is added to the plugin default
func (t *Template) impliesConnection(p *Param) bool {
	src := p.DefaultFrom["source"]
	return (src == "modbus" || src == "sunspec") && len(t.ModbusChoices()) > 0
}

// resolveDefaultNames makes `.<param>:default` usable in render, as go templates don't allow `:` in names
func (t *Template) resolveDefaultNames() string {
	res := t.Render
	for _, p := range t.Params {
		if p.DefaultFrom != nil {
			key := p.Name + defaultSuffix
			res = strings.ReplaceAll(res, " ."+key+" ", fmt.Sprintf(" (index $ %q) ", key))
		}
	}
	return res
}

// addDefaultValues adds a `<param>:default` value for each param with plugin default. It is a single
// line plugin config providing the configured value or else the plugin's reading.
func (t *Template) addDefaultValues(tmpl *template.Template, values map[string]any) error {
	for _, p := range t.Params {
		if p.DefaultFrom == nil {
			continue
		}

		key := p.Name + defaultSuffix

		b, err := yaml.Marshal(p.DefaultFrom)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}

		// values are already quoted for yaml
		source, err := tmpl.New(key).Parse(quotedActionRegex.ReplaceAllString(string(b), "$1"))
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}

		var out bytes.Buffer
		if err := source.Execute(&out, values); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}

		data := map[string]any{
			"ctx":     values,
			"value":   values[p.Name],
			"config":  p.DefaultFrom,
			"default": strings.TrimSpace(out.String()),
			"modbus":  t.impliesConnection(&p),
		}

		out.Reset()
		if err := tmpl.ExecuteTemplate(&out, "param-default", data); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}

		var conf map[string]any
		if err := yaml.Unmarshal(out.Bytes(), &conf); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}

		// json is valid single line yaml
		if b, err = json.Marshal(conf); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		values[key] = string(b)
	}

	return nil
}

// RenderDefault renders the plugin config reading the param's default value, ignoring a configured value
func RenderDefault(class Class, param string, other map[string]any) (Param, map[string]any, error) {
	name, _ := other["template"].(string)
	tmpl, err := ByName(class, name)
	if err != nil {
		return Param{}, nil, err
	}

	i, p := tmpl.ParamByName(param)
	if i == -1 || p.DefaultFrom == nil {
		return Param{}, nil, errors.New("param has no plugin default: " + param)
	}

	other = maps.Clone(other)
	maps.DeleteFunc(other, func(k string, _ any) bool { return strings.EqualFold(k, p.Name) })

	// ByName shares the params
	tmpl.Params = slices.Clone(tmpl.Params)

	// other params may still be incomplete in the form
	for i := range tmpl.Params {
		if pp := &tmpl.Params[i]; !slices.Contains(p.Requires, pp.Name) {
			pp.Required = false
			pp.Pattern = nil
		}
	}

	tmpl.Render = fmt.Sprintf("{{ .%s }}", p.Name+defaultSuffix)

	b, _, err := tmpl.RenderResult(class, RenderModeInstance, other)
	if err != nil {
		return Param{}, nil, err
	}

	var res map[string]any
	return p, res, yaml.Unmarshal(b, &res)
}
