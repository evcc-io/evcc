package util

import (
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestSharder(t *testing.T) {
	type S struct {
		A, B string
	}

	s := NewSharder("foo", S{"a", "b"})

	assert.Equal(t, map[string]any{
		"A": "a",
		"B": "b",
	}, maps.Collect(s.AllShards()), "non-cached")

	assert.Equal(t, map[string]any{
		"A": "a",
		"B": "b",
	}, maps.Collect(s.ModifiedShards()), "cache cold")

	assert.Equal(t, map[string]any{}, maps.Collect(s.ModifiedShards()), "cache warm")

	s = NewSharder("foo", S{"a", "c"})

	assert.Equal(t, map[string]any{
		"B": "c",
	}, maps.Collect(s.ModifiedShards()), "cache modied")
}

type ptrMarshaler struct{ V int }

func (p *ptrMarshaler) MarshalJSON() ([]byte, error) { return []byte("1"), nil }

func TestSharderNested(t *testing.T) {
	type Day struct {
		Energy float64 `json:"energy"`
	}
	type Solar struct {
		Today      Day          `json:"today"`
		Timeseries []float64    `json:"timeseries"`
		At         time.Time    `json:"at"`     // value receiver marshaler, not split
		Custom     ptrMarshaler `json:"custom"` // pointer receiver marshaler, not split
		Hidden     string       `json:"-"`
	}
	type S struct {
		Solar *Solar `json:"solar"`
	}

	at := time.Unix(0, 0)
	solar := func(energy float64) *Solar {
		return &Solar{Day{energy}, []float64{1, 2}, at, ptrMarshaler{1}, "secret"}
	}
	all := func(energy float64) map[string]any {
		return map[string]any{
			"solar.today.energy": energy,
			"solar.timeseries":   []float64{1, 2},
			"solar.at":           at,
			"solar.custom":       ptrMarshaler{1},
		}
	}

	s := NewSharder("nested", S{solar(1)})
	assert.Equal(t, all(1), maps.Collect(s.ModifiedShards()), "split")

	s = NewSharder("nested", S{solar(2)})
	assert.Equal(t, map[string]any{"solar.today.energy": 2.0}, maps.Collect(s.ModifiedShards()), "modified leaf only")

	nilSolar := map[string]any{"solar": (*Solar)(nil)}

	s = NewSharder("nested", S{})
	assert.Equal(t, nilSolar, maps.Collect(s.ModifiedShards()), "nil struct")

	s = NewSharder("nested", S{solar(2)})
	assert.Equal(t, all(2), maps.Collect(s.ModifiedShards()), "struct returns with all shards")

	s = NewSharder("nested", S{})
	assert.Equal(t, nilSolar, maps.Collect(s.ModifiedShards()), "nil again")
}
