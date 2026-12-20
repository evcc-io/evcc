package curtailer

import (
	"testing"

	"github.com/evcc-io/evcc/util/templates"
	"github.com/evcc-io/evcc/util/test"
)

var acceptable = []string{
	"connect: connection refused",        // sunspec connects on creation
	"curtailpower requires nominalpower", // the nominal power defaults to 0 in unit tests
}

func TestTemplates(t *testing.T) {
	templates.TestClass(t, templates.Curtailer, func(t *testing.T, values map[string]any) {
		t.Helper()

		if _, err := NewFromConfig(t.Context(), "template", values); err != nil && !test.Acceptable(err, acceptable) {
			t.Log(values)
			t.Error(err)
		}
	})
}
