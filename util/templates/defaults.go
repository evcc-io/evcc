package templates

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

//go:embed defaults.yaml
var defaults []byte

// additional params, e.g. shared by the templates of a vendor
//
//go:embed defaults-*.yaml
var defaultsFS embed.FS

type configDefaults struct {
	Params  []Param // Default values for common parameters
	Presets map[string][]Param
	Modbus  struct { // Details about possible ModbusInterfaces and ModbusConnectionTypes
		Definitions []Param
		Interfaces  map[string][]string // Information about physical modbus interface types (rs485, tcpip)
		Types       map[string]struct { // Details about different ways to connect to a ModbusInterface and its defaults
			Description TextLanguage
			Params      []Param
		}
	}
	DeviceGroups map[string]TextLanguage // Default device groups
}

// read the actual config into the struct, but only once
func (c *configDefaults) Load() {
	// if params are initialized, defaults have been loaded
	if c.Params != nil {
		return
	}

	// panic on unknown fields
	dec := yaml.NewDecoder(bytes.NewReader(defaults))
	dec.KnownFields(true)

	if err := dec.Decode(&c); err != nil {
		panic("failed to parse config defaults: " + err.Error())
	}

	if err := c.loadParams(defaultsFS); err != nil {
		panic("failed to parse config defaults: " + err.Error())
	}

	// inherit shared param properties into modbus definitions, except examples
	// which would render into every modbus template
	for i, p := range c.Modbus.Definitions {
		if idx, def := c.ParamByName(p.Name); idx >= 0 {
			example := p.Example
			p.OverwriteProperties(def)
			p.Example = example
			c.Modbus.Definitions[i] = p
		}
	}

	for name, preset := range c.Presets {
		for i := range preset {
			if err := c.resolveOverride(&preset[i]); err != nil {
				panic(fmt.Sprintf("failed to parse config defaults: preset %s: %v", name, err))
			}
		}
	}

	// resolve modbus param references
	for typ := range c.Modbus.Types {
		for i, p := range c.Modbus.Types[typ].Params {
			if idx := slices.IndexFunc(c.Modbus.Definitions, func(pd Param) bool {
				return pd.Name == p.Name
			}); idx >= 0 {
				p.OverwriteProperties(c.Modbus.Definitions[idx])
				c.Modbus.Types[typ].Params[i] = p
			}
		}
	}
}

// loadParams appends the params of the additional defaults files
func (c *configDefaults) loadParams(fsys fs.FS) error {
	files, err := fs.Glob(fsys, "defaults-*.yaml")
	if err != nil {
		return err
	}

	for _, file := range files {
		b, err := fs.ReadFile(fsys, file)
		if err != nil {
			return err
		}

		var res struct{ Params []Param }
		if err := yaml.Load(b, &res, yaml.WithKnownFields()); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}

		for _, p := range res.Params {
			if i, _ := c.ParamByName(p.Name); i >= 0 {
				return fmt.Errorf("%s: duplicate param: %s", file, p.Name)
			}
			c.Params = append(c.Params, p)
		}
	}

	return nil
}

// resolveOverride applies the override referenced by a suffixed name like `maxchargepower+set`
// and renames the param to its base name. Explicit param properties take precedence.
func (c *configDefaults) resolveOverride(p *Param) error {
	base, _, ok := strings.Cut(p.Name, "+")
	if !ok {
		return nil
	}

	i, override := c.ParamByName(strings.ToLower(p.Name))
	if i == -1 {
		return fmt.Errorf("could not find param override definition: %s", p.Name)
	}

	p.OverwriteProperties(override)
	p.Name = base

	return nil
}

// return the param with the given name
func (c *configDefaults) ParamByName(name string) (int, Param) {
	for i, param := range c.Params {
		if param.Name == name {
			return i, param
		}
	}
	return -1, Param{}
}

// ModbusDefault returns the default value for a modbus parameter
func (c *configDefaults) ModbusDefault(name string) any {
	for _, p := range c.Modbus.Definitions {
		if p.Name == name {
			return p.Default
		}
	}
	return nil
}
