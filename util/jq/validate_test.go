package jq

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"testing"
	"time"

	"github.com/itchyny/gojq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidate(t *testing.T) {
	state := []byte(`{
		"title": "Home", "gridPower": -1200.5, "currents": [1.5, 2, 3],
		"loadpoints": [
			{"title": "Garage", "power": 1400, "mode": "pv", "charging": true},
			{"title": "Carport", "power": 0, "mode": "off", "charging": false}
		]
	}`)

	for _, tc := range []struct {
		query    string
		expected any
	}{
		{`.title`, "Home"},
		{`."title"`, "Home"},
		{`.["title"]`, "Home"},
		{`.loadpoints[0].title`, "Garage"},
		{`.loadpoints[-1]["title"]`, "Carport"},
		{`.currents[1:]`, []any{2.0, 3.0}},
		{`.title.foo? // "none"`, "none"},
		{`.missing | select(.) // -1`, -1},
		{`[.loadpoints[].title]`, []any{"Garage", "Carport"}},
		{`[.loadpoints[] | select(.charging and .power > 0) | .title]`, []any{"Garage"}},
		{`.loadpoints[] | select(.mode == "off" or (.title | startswith("X"))) | .title`, "Carport"},
		{`.loadpoints | map(.power) | add`, 1400.0},
		{`.loadpoints | map(select(.charging | not)) | length`, 1},
		{`.loadpoints | map(.charging) | any`, true},
		{`if .gridPower < 0 then "export" elif .gridPower == 0 then "none" else "import" end`, "export"},
		{`.gridPower | abs | round`, 1201.0},
		{`(.currents | max)`, 3.0},
	} {
		t.Run(tc.query, func(t *testing.T) {
			query, err := gojq.Parse(tc.query)
			require.NoError(t, err)
			require.NoError(t, Validate(query))

			res, err := Query(query, state)
			require.NoError(t, err)
			assert.EqualValues(t, tc.expected, res)
		})
	}
}

func TestValidateUnsupported(t *testing.T) {
	for _, q := range []string{
		// duplicates or creates values
		`. + .`, `"a" * 1000`, `., .`, `{a: .}`, `"\(.)"`, `@json`, `..`, `-(.a)`,
		`[[.]]`, `[.] | [.]`, `[.[] | map(.)]`, `map(.) | map(.)`,
		// combines multiple results
		`.a[] == .b[]`, `.[] and .[]`, `select(.[])`, `select(.a | .[])`, `select([.[]])`, `if .[] then 1 else 2 end`,
		`if . then 1 elif .[] then 2 else 3 end`,
		// arbitrary programs
		`def f: f; f`, `. as $x | $x`, `$ENV`, `reduce .[] as $x (0; .)`, `foreach .[] as $x (0; .)`,
		`label $x | break $x`, `try . catch .`, `.a = 1`, `.a |= 1`, `import "a" as a; .`,
		`range(10)`, `recurse`, `test("a")`, `halt`, `input`, `env`,
		// unsupported operations hidden in supported ones
		`.[.a]`, `.["\(.)"]`, `."\(.)"`, `.a[.b:]`, `.a[:(.b | range(9))]`, `.a.["a", "b"]`,
		`has(.a)`, `startswith("\(.)")`, `(. | (. + .))`, `. // (. + .)`, `. | if . then . + . end`,
		`if . then 1 elif . then range(9) end`, `if . then 1 else range(9) end`, `[range(9)]`, `map(range(9))`,
		`select(. == (. + .))`, `1[range(9)]?`, `(1 | range(9)).a`, `-(range(9))`,
	} {
		t.Run(q, func(t *testing.T) {
			query, err := gojq.Parse(q)
			require.NoError(t, err)
			assert.Error(t, Validate(query))
		})
	}
}

// TestValidateMemory ensures that repeating supported operations does not multiply the memory used
func TestValidateMemory(t *testing.T) {
	var sb strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&sb, `{"a": [%d, "abc", {"b": [1, 2, 3]}], "c": "def"},`, i)
	}
	input := []byte("[" + sb.String() + "[]]")

	defer debug.SetGCPercent(debug.SetGCPercent(10)) // keep the heap close to live memory

	for _, q := range []string{
		`[` + strings.Repeat(`.[]? | `, 1000) + `.]`,
		`[.[]` + strings.Repeat(` | select(. == .)`, 400) + `]`,
		`[.[]` + strings.Repeat(` | (.a // .)`, 700) + `]`,
		`[.[]` + strings.Repeat(` | (.[]? // .)`, 500) + `]`,
		`[.[] | .[]?` + strings.Repeat(` | add?`, 1000) + `]`,
		`map(.a?)` + strings.Repeat(` | add`, 1000),
		`[.[] | "` + strings.Repeat("a", 8000) + `"]`,
	} {
		t.Run(q[:min(len(q), 40)], func(t *testing.T) {
			query, err := gojq.Parse(q)
			require.NoError(t, err)
			require.NoError(t, Validate(query))

			heap := func() uint64 {
				s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
				metrics.Read(s)
				return s[0].Value.Uint64()
			}

			runtime.GC()
			base, peak := heap(), uint64(0)

			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = Query(query, input)
			}()

			for running := true; running; {
				select {
				case <-done:
					running = false
				case <-time.After(time.Millisecond):
				}
				if n := heap(); n > base {
					peak = max(peak, n-base)
				}
			}

			assert.Less(t, peak>>20, uint64(32), "MiB")
			t.Logf("%d KiB", peak>>10)
		})
	}
}
