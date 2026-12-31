package tariff

import (
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/evcc-io/evcc/util/test"
	"github.com/stretchr/testify/assert"
	"go.yaml.in/yaml/v4"
)

var acceptable = []string{
	api.ErrMissingCredentials.Error(),
	api.ErrMissingToken.Error(),
	"invalid zipcode",                                  // grünstromindex
	"invalid apikey format",                            // octopusenergy
	"missing region",                                   // octopusenergy
	"missing securitytoken",                            // entsoe
	"cannot define region and postcode simultaneously", // ngeso
}

func TestTemplates(t *testing.T) {
	templates.TestClass(t, templates.Tariff, func(t *testing.T, values map[string]any) {
		t.Helper()

		if _, err := NewFromConfig(t.Context(), "template", values); err != nil && !test.Acceptable(err, acceptable) {
			t.Log(values)
			t.Error(err)
		}
	})
}

// TestTemplatesAverage covers templates that hardcode a features list, which previously
// collided with the generic "average by hour" feature also rendering a features key
func TestTemplatesAverage(t *testing.T) {
	for _, name := range []string{"edf-tempo", "edf-ejp", "voltcast"} {
		t.Run(name, func(t *testing.T) {
			tmpl, err := templates.ByName(templates.Tariff, name)
			if err != nil {
				t.Fatal(err)
			}

			values := tmpl.Defaults(templates.RenderModeUnitTest)
			values["template"] = tmpl.Template
			values["average"] = true

			b, _, err := tmpl.RenderResult(templates.Tariff, templates.RenderModeInstance, values)
			if err != nil {
				t.Log(string(b))
				t.Fatal(err)
			}

			var instance struct {
				Features []string `yaml:"features"`
			}
			if err := yaml.Unmarshal(b, &instance); err != nil {
				t.Log(string(b))
				t.Fatal(err)
			}

			assert.ElementsMatch(t, []string{"cacheable", "average"}, instance.Features)
		})
	}
}
