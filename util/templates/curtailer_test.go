package templates

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// every meter curtailer link must resolve and every curtailer must be linked
func TestCurtailerLinks(t *testing.T) {
	linked := make(map[string]bool)

	for _, tmpl := range ByClass(Meter) {
		if tmpl.Curtailer == "" {
			continue
		}

		_, err := ByName(Curtailer, tmpl.Curtailer)
		require.NoError(t, err, "meter %s: curtailer %s", tmpl.Template, tmpl.Curtailer)

		linked[tmpl.Curtailer] = true
	}

	for _, tmpl := range ByClass(Curtailer) {
		assert.True(t, linked[tmpl.Template], "curtailer %s not linked from any meter template", tmpl.Template)
	}
}
