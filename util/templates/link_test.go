package templates

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLinkPushdown(t *testing.T) {
	tmpl, err := fromBytes([]byte(`
template: link-demo
protocols: []
link: https://example.com/generic
products:
  - brand: Plain
  - brand: Own
    link: https://example.com/own
params:
  - name: host
    required: true
render: |
  type: demo
`))
	require.NoError(t, err)

	require.Equal(t, "https://example.com/generic", tmpl.Products[0].Link)
	require.Equal(t, "https://example.com/own", tmpl.Products[1].Link)

	b, err := tmpl.RenderDocumentation(tmpl.Products[1], "en")
	require.NoError(t, err)
	require.Contains(t, string(b), "link: https://example.com/own")
}

func TestLinkInvalid(t *testing.T) {
	_, err := fromBytes([]byte(`
template: link-invalid
protocols: []
link: example.com
products:
  - brand: Plain
params:
  - name: host
    required: true
render: |
  type: demo
`))
	require.ErrorContains(t, err, "invalid link")
}
