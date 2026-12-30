package templates

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadDefaultParams(t *testing.T) {
	fsys := func(s string) fstest.MapFS {
		return fstest.MapFS{"defaults-foo.yaml": {Data: []byte(s)}}
	}

	c := configDefaults{Params: []Param{{Name: "foo"}}}
	require.NoError(t, c.loadParams(fsys("params:\n- name: foo+bar\n")))
	i, _ := c.ParamByName("foo+bar")
	assert.Equal(t, 1, i)

	assert.ErrorContains(t, c.loadParams(fsys("params:\n- name: foo\n")), "duplicate param: foo")
	assert.Error(t, c.loadParams(fsys("presets: {}\n")))
}
