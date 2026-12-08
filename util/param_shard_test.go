package util

import (
	"maps"
	"sync"
	"testing"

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

// run with -race
func TestSharderConcurrent(t *testing.T) {
	type S struct {
		A int
	}

	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			for j := range 100 {
				for range NewSharder("concurrent", S{i + j}).ModifiedShards() {
				}
			}
		})
	}
	wg.Wait()
}
