package templates

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/template"

	"github.com/spf13/cast"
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

	// decoding a node does not reject unknown fields
	b, err := yaml.Marshal(expandAliases(&n))
	if err != nil {
		return err
	}
	if err := yaml.Load(b, (*plain)(p), yaml.WithKnownFields()); err != nil {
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

// expandAliases returns a copy of the node that is independent of the anchors of its document
func expandAliases(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode {
		return expandAliases(node.Alias)
	}

	n := *node
	n.Anchor = ""
	n.Content = make([]*yaml.Node, len(node.Content))
	for i, c := range node.Content {
		n.Content[i] = expandAliases(c)
	}
	return &n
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

		b, err := yaml.Marshal(p.DefaultFrom)
		if err != nil {
			return err
		}

		// the device connection is implied, a fixed id addresses another unit
		text := string(b)
		if src := p.DefaultFrom["source"]; (src == "modbus" || src == "sunspec") && len(t.ModbusChoices()) > 0 {
			include := "modbus"
			if p.DefaultFrom["id"] != nil {
				include = "modbus-connection"
			}
			text += fmt.Sprintf("{{ include %q . }}", include)
		}

		key := p.Name + defaultSuffix

		tmpl, err := tmpl.New(key).Parse(text)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}

		var out bytes.Buffer
		if err := tmpl.Execute(&out, values); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}

		conf := map[string]any{"source": "fallback"}

		var source map[string]any
		if err := yaml.Unmarshal(out.Bytes(), &source); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		conf["fallback"] = source

		// values are already quoted for yaml
		var value any
		if err := yaml.Unmarshal([]byte(cast.ToString(values[p.Name])), &value); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		conf["value"] = value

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
	tmpl.Render = fmt.Sprintf("{{ .%s }}", p.Name+defaultSuffix)

	b, _, err := tmpl.RenderResult(class, RenderModeInstance, other)
	if err != nil {
		return Param{}, nil, err
	}

	var res map[string]any
	return p, res, yaml.Unmarshal(b, &res)
}
