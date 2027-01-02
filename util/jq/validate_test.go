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
		{`.gridPower / 1000 | round`, -1.0},
		{`100 - .currents[1] + -1`, 97.0},
		{`.currents[2] % 2`, 1},
		{`.missing + 1`, 1},
		{`.gridPower + 0 + .currents[0]`, -1199.0},
		{`.gridPower / 1000 - .currents[1] / 1000`, -1.2025},
		{`(.currents | length) + .currents[1] + .missing`, 5.0},
		{`[.loadpoints[] | .power + 0 + .power]`, []any{2800.0, 0.0}},
		{`[.loadpoints[] | {kw: (.power / 1000)}]`, []any{map[string]any{"kw": 1.4}, map[string]any{"kw": 0.0}}},
		{
			`{title, "grid": {power: .gridPower}, loadpoints: [.loadpoints[] | {title, mode}], powers: .loadpoints | map(.power)}`,
			map[string]any{
				"title": "Home", "grid": map[string]any{"power": -1200.5}, "powers": []any{1400.0, 0.0},
				"loadpoints": []any{map[string]any{"title": "Garage", "mode": "pv"}, map[string]any{"title": "Carport", "mode": "off"}},
			},
		},
		{`.loadpoints | min_by(.power) | .title`, "Carport"},
		{`[.loadpoints[] | select(.power >= 0)] | max_by(.power) | .title`, "Garage"},
		{`{titles: (.loadpoints | sort_by(.title) | map(.title))}`, map[string]any{"titles": []any{"Carport", "Garage"}}},
		{`.loadpoints | unique_by(.["mode"]) | first | .title`, "Carport"},
		{`.currents | reverse | last`, 1.5},
		{`.currents | sort | unique | flatten | add`, 6.5},
		{`.loadpoints[0] | keys`, []any{"charging", "mode", "power", "title"}},
		{`[.loadpoints[] | .[] | strings] | length`, 4},
		{`{loadpoints: (.loadpoints | map_values({title}))}`, map[string]any{"loadpoints": []any{map[string]any{"title": "Garage"}, map[string]any{"title": "Carport"}}}},
		{`{first: (.loadpoints[0] | map_values(strings))}`, map[string]any{"first": map[string]any{"title": "Garage", "mode": "pv"}}},
		{`first(.loadpoints[] | select(.power == 0)).title`, "Carport"},
		{`last(.currents[])`, 3.0},
		{`[limit(2; .currents[])]`, []any{1.5, 2.0}},
		{`.loadpoints | any(.charging) and (all(.charging) | not)`, true},
		{`isempty(.loadpoints[] | select(.power < 0))`, true},
		{`add(.loadpoints[].power)`, 1400.0},
		{`.loadpoints[0] | del(.power) | del(.["mode"])`, map[string]any{"title": "Garage", "charging": true}},
		{`.title | ascii_downcase | trimstr("h") | ascii_upcase`, "OME"},
		{`"2026-12-27T12:00:00+01:00" | fromdate | todate`, "2026-12-27T11:00:00Z"},
		{`" true " | ltrim | rtrim | toboolean`, true},
		{`.title | ltrimstr("Ho") | rtrimstr("e") | trim`, "m"},
		{`.title | contains("om")`, true},
		{`.gridPower | trunc`, -1200.0},
		{`now - now % 1 > 0 and (now | tonumber) + .gridPower > 0`, true},
		{`1798369200 | strftime("%F %H:%M")`, "2026-12-27 11:00"},
		{`"2026-12-27" | strptime("%Y-%m-%d") | mktime`, 1798329600},
		{`1798369200 | gmtime | mktime`, 1798369200},
		{`1798369200 | (localtime | strftime("%H")) == strflocaltime("%H")`, true},
		{`[.currents[] | select((now | strflocaltime("%F")) == (now | strflocaltime("%F")))] | length`, 3},
		{`if .title then {title} else null end`, map[string]any{"title": "Home"}},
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
		`. + .`, `"a" * 1000`, `., .`, `"\(.)"`, `@json`, `..`, `-(.a)`,
		`[[.]]`, `[.] | [.]`, `[.[] | map(.)]`, `map(.) | map(.)`,
		`.a + .b`, `.a - .b`, `.a / .b`, `.a % .b`, `.a * 2`, `2 * .a`, `. + "a"`, `. / ""`, `. + null`, `. + [1]`, `. + (1 | .)`,
		`(. + .) + 1`, `1 + (. + .)`, `{a: .} + 1`, `1 - {a: .}`, `[[.] + 1]`, `{a: (.[] + 1)}`, `. == (.[] + 1)`,
		`. + ` + strings.Repeat("9", maxNumber+1), `. + -` + strings.Repeat("9", maxNumber+1),
		`.a + 0 * .b`, `(.a + 0) * (.b + 0)`, `.a + (.b + .c)`, `(.a | length | .b) + .c`, `(.a + 0)[0]? + .b`, `(.a // 0) + .b`,
		`.[] + 0 + .[]`, `.[] + 0 + .a`, `.a + 0 + (.b | .[])`, `{a: .} + (. + 0)`, `[.] + 0 + ([.] | length)`,
		`length` + strings.Repeat(` | . + 0 + .`, maxCopies+1),
		// combines multiple results
		`.a[] == .b[]`, `.[] and .[]`, `select(.[])`, `select(.a | .[])`, `if .[] then 1 else 2 end`,
		`if . then 1 elif .[] then 2 else 3 end`,
		// objects with overlapping fields must not be processed
		`{a: ., b: .} | {a: ., b: .}`, `{a: .}.a`, `({a: .}).a`, `{a: .} == {a: .}`, `[{a: .}] | length`, `[{a: .}][0]`,
		`map({a: .}) | add`, `(. // {a: .}) | .`, `(if . then {a: .} end) | .`, `select({a: .})`, `{a: ({b: .} | .b)}`,
		`{a: .[]}`, `{a: ., b: .c[]}`, `{a: [[.]]}`, `{a: [.[] | [.]]}`, `[.[] | {a: .b[]}]`,
		`{(.a): 1}`, `{"\(.a)": 1}`, `{$x}`, `{a: (. + .)}`, `{a: [range(9)]}`,
		`{` + strings.Repeat(`a: ., `, maxCopies) + `b: .}`, `{a: {` + strings.Repeat(`a: ., `, maxCopies-1) + `b: .}}`,
		// repeated literals and aggregations
		`[.[] | "` + strings.Repeat("a", maxLiteral+1) + `"]`, `.` + strings.Repeat(` | select(add)`, maxCopies+1),
		`.` + strings.Repeat(` | sort`, maxCopies+1), `.` + strings.Repeat(` | min_by(.a)`, maxCopies+1),
		// larger than the input or not limited to fields
		`tojson`, `tostring`, `transpose`, `join(",")`, `split(",")`, `explode`, `to_entries`, `with_entries(.)`, `walk(.)`,
		`combinations`, `paths`, `flatten(1)`, `min_by(.[])`, `sort_by(.a[])`,
		`sort_by(.a, .b)`, `sort_by([.])`, `sort_by(. + 0)`, `group_by(.a)`, `sort_by(.a[.b])`, `max_by(.a | .b)`, `min_by(1)`, `min_by({a: .})`,
		`contains(.a)`, `contains([1])`, `ltrimstr(.a)`, `{a: .} | keys`, `[.[] | sort_by(.a | map(.))]`,
		`[now` + strings.Repeat(` | gmtime | .[]`, 3) + `]`, `[now | localtime[]]`, `[now | strftime("%F") | strptime("%F") | .[]]`,
		`gmtime`, `gmtime | length`, `(gmtime | .) | mktime`, `(. // gmtime) | mktime`, `gmtime | (mktime, .)`, `gmtime[0] | mktime`, `map(gmtime)`,
		`strptime(.a) | mktime`, `gmtime | strftime(.a)`,
		`min_window(.a)`, `max_window(. | length)`, `min_window({a: .})`, `.` + strings.Repeat(` | min_window(1)`, maxCopies/2+1),
		`strftime(.a)`, `strftime("%999d")`, `strftime("%F" + "")`, `strftime(1)`, `strflocaltime("%_9d")`, `strptime(.a)`,
		`strftime("` + strings.Repeat("a", maxFormat+1) + `")`, `.` + strings.Repeat(` | gmtime | mktime`, maxCopies/4+1),
		`map_values(.) | map_values(.)`, `[.[] | map_values(.)]`, `map_values([.])`, `map_values({a: .}) | .`, `map_values(. + .)`, `map_values(., .)`,
		`[limit(2; .[] | [.])]`, `limit(.a; .[])`, `{a: limit(2; .b[])}`, `limit(2; {a: .})`, `limit(9; range(9))`,
		`first({a: .})`, `first(range(9))`, `first(., .)`, `last([.] | [.])`, `add([.])`, `add(.[]) | add(.[])`, `add({a: .})`, `any(range(9))`, `any({a: .})`, `isempty([[.]])`,
		`any(.[]; .)`, `del(.[])`, `del(.a, .b)`, `del(.a[.b])`, `del(..)`, `pick(.a)`, `first(gmtime)`, `[first(gmtime | .[])]`,
		`.` + strings.Repeat(` | ascii_downcase`, maxCopies+1), `.` + strings.Repeat(` | del(.a)`, maxCopies+1), `index("a")`, `indices("a")`,
		// arbitrary programs
		`def f: f; f`, `. as $x | $x`, `. as $x | .`, `. as $x | . + .`, `[.a as [$x] | .]`, `$ENV`, `reduce .[] as $x (0; .)`, `foreach .[] as $x (0; .)`,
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
		fmt.Fprintf(&sb, `{"a": [%d, "abc", {"b": [1, 2, 3]}], "c": "def", "w": [[0, 1, 2]]},`, i)
	}
	input := []byte("[" + sb.String() + "[]]")

	defer debug.SetGCPercent(debug.SetGCPercent(10)) // keep the heap close to live memory

	queries := []string{
		`[` + strings.Repeat(`.[]? | `, 1000) + `.]`,
		`[.[]` + strings.Repeat(` | select(. == .)`, 400) + `]`,
		`[.[]` + strings.Repeat(` | (.a // .)`, 700) + `]`,
		`[.[]` + strings.Repeat(` | (.[]? // .)`, 500) + `]`,
		`[.[] | .[]?` + strings.Repeat(` | add?`, maxCopies) + `]`,
		`map(.a?)` + strings.Repeat(` | add`, maxCopies),
		`[.[] | {` + strings.Repeat(`a: ., `, maxCopies-1) + `b: .}]`,
		`{` + strings.Repeat(`a: [.[] | .c?], `, maxCopies/2-1) + `b: [.[] | {c: .}]}`,
		`[.[] | "` + strings.Repeat("a", maxLiteral) + `"] | add`,
		`{` + strings.Repeat(`a: [.[] | length + 99999999999999999999], `, maxCopies-1) + `b: 1}`,
		`[.[] | length` + strings.Repeat(` + 99999999999999999999`, 1000) + `]`,
		`[.[] | length` + strings.Repeat(` | . + 0 + .`, maxCopies) + `]`,
		`{` + strings.Repeat(`a: map_values(.), `, maxCopies-1) + `b: map_values(.)}`,
		`{` + strings.Repeat(`a: add(.[] | .a?), `, maxCopies/2-1) + `b: 1}`,
		`[.[] | .c?` + strings.Repeat(` | select(ascii_downcase)`, maxCopies) + `]`,
		`[.[]` + strings.Repeat(` | select(any(.[]?) | not)`, 100) + `]`,
		`{` + strings.Repeat(`a: [.[] | length | gmtime | mktime], `, maxCopies/5-1) + `b: [.[] | length | localtime | mktime]}`,
		`{` + strings.Repeat(`a: [.[] | length | strftime("%c%c%c%c%c%c%c%c")], `, maxCopies/5-1) + `b: 1}`,
		`[.[] | length` + strings.Repeat(` | select(strftime("%c%c%c%c%c%c%c%c"))`, maxCopies/4) + `]`,
		`.` + ` | select(map(.a?) | add | (. // 1))`,
		`.` + strings.Repeat(` | select(.[0:2000] | add | (. // 1))`, maxCopies),
		`.` + strings.Repeat(` | select(any | (. // 1))`, maxCopies),
	}

	queries = append(queries,
		`{`+strings.Repeat(`a: [.[] | .w? | min_window(1)], `, maxCopies/3-1)+`b: 1}`,
		`[.[] | .w?`+strings.Repeat(` | select(min_window(1))`, maxCopies/2)+`]`,
	)

	// results of repeated functions are kept by select
	for _, f := range []string{
		"del(.[0])", "sort", "unique", "reverse", "flatten", "keys", "sort_by(.a?)", "min_by(.a?)", "max_by(.)", "unique_by(.a?)",
	} {
		queries = append(queries,
			`.[0:2000]`+strings.Repeat(` | `+f, maxCopies),
			`.[0:2000]`+strings.Repeat(` | select(`+f+` | (. // 1))`, maxCopies),
		)
	}

	for _, q := range queries {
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

			assert.Less(t, peak>>20, uint64(24), "MiB")
			t.Logf("%d KiB", peak>>10)
		})
	}
}
