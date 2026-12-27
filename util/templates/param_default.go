package templates

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// defaultSuffix names the generated include of a param with plugin default, e.g. `maxacpower+default`
const defaultSuffix = "+default"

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

// defaultDefines returns a `<param>+default` define for each param with plugin default.
// It provides the configured value or else the plugin's reading.
func (t *Template) defaultDefines() (string, error) {
	var sb strings.Builder

	for _, p := range t.Params {
		if p.DefaultFrom == nil {
			continue
		}

		b, err := yaml.Marshal(p.DefaultFrom)
		if err != nil {
			return "", err
		}

		fmt.Fprintf(&sb, "\n{{- define %q }}\nsource: default\nvalue: {{ .%s }}\ndefault:", p.Name+defaultSuffix, p.Name)

		// the device connection is implied, a fixed id addresses another unit
		if src := p.DefaultFrom["source"]; (src == "modbus" || src == "sunspec") && len(t.ModbusChoices()) > 0 {
			include := "modbus"
			if p.DefaultFrom["id"] != nil {
				include = "modbus-connection"
			}
			fmt.Fprintf(&sb, "\n  {{- include %q . | indent 2 }}", include)
		}

		for line := range strings.Lines(string(b)) {
			sb.WriteString("\n  " + strings.TrimRight(line, "\n"))
		}
		sb.WriteString("\n{{- end }}")
	}

	return sb.String(), nil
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
	tmpl.Render = fmt.Sprintf("{{ include %q . }}", p.Name+defaultSuffix)

	b, _, err := tmpl.RenderResult(class, RenderModeInstance, other)
	if err != nil {
		return Param{}, nil, err
	}

	var res map[string]any
	return p, res, yaml.Unmarshal(b, &res)
}
