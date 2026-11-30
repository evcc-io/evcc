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

func TestSharderNested(t *testing.T) {
	type Day struct {
		Energy float64 `json:"energy"`
	}
	type Solar struct {
		Today      Day       `json:"today"`
		Timeseries []float64 `json:"timeseries"`
		At         time.Time `json:"at"` // json.Marshaler, not split
	}
	type S struct {
		Solar *Solar `json:"solar"`
	}

	at := time.Unix(0, 0)
	s := NewSharder("nested", S{&Solar{Day{1}, []float64{1, 2}, at}})

	assert.Equal(t, map[string]any{
		"solar.today.energy": 1.0,
		"solar.timeseries":   []float64{1, 2},
		"solar.at":           at,
	}, maps.Collect(s.ModifiedShards()), "split")

	s = NewSharder("nested", S{&Solar{Day{2}, []float64{1, 2}, at}})
	assert.Equal(t, map[string]any{
		"solar.today.energy": 2.0,
	}, maps.Collect(s.ModifiedShards()), "modified leaf only")

	s = NewSharder("nested", S{})
	assert.Equal(t, map[string]any{
		"solar": (*Solar)(nil),
	}, maps.Collect(s.ModifiedShards()), "nil struct")

	s = NewSharder("nested", S{&Solar{Day{2}, []float64{1, 2}, at}})
	assert.Len(t, maps.Collect(s.ModifiedShards()), 3, "struct returns with all shards")

	s = NewSharder("nested", S{})
	assert.Len(t, maps.Collect(s.ModifiedShards()), 1, "nil again")
}
