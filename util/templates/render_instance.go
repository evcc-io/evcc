package templates

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/evcc-io/evcc/util"
	"go.yaml.in/yaml/v4"
)

// Instance is an actual instantiated template
type Instance struct {
	Type  string
	Other map[string]any `yaml:",inline"`
}

// RenderInstance renders an actual configuration instance
func RenderInstance(ctx context.Context, class Class, other map[string]any) (*Instance, error) {
	var cc struct {
		Template string
		Title    string
		Other    map[string]any `mapstructure:",remain"`
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	tmpl, err := ByName(class, cc.Template)
	if err != nil {
		return nil, err
	}

	if tmpl.Deprecated {
		device := class.String()
		if cc.Title != "" {
			device += " '" + cc.Title + "'"
		}
		// other devices carry their title in the context logger
		log := util.ContextLoggerWithDefault(ctx, util.NewLogger("template"))
		log.WARN.Printf("%s: template '%s' is deprecated and may not contain the latest fixes, check for a replacement", device, cc.Template)
	}

	b, _, err := tmpl.RenderResult(class, RenderModeInstance, other)
	if err != nil {
		return nil, util.NewConfigError(err)
	}

	if os.Getenv("EVCC_TEMPLATE_RENDER") == cc.Template {
		fmt.Println(string(b))
	}

	var instance Instance
	if err := yaml.Unmarshal(b, &instance); err != nil {
		return nil, fmt.Errorf("%w:\n%s", err, string(b))
	}

	if instance.Type == "" {
		return nil, errors.New("empty instance type- check for missing usage")
	}

	return &instance, nil
}
