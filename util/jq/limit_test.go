package jq

import (
	"context"
	"runtime/metrics"
	"strings"
	"testing"
	"time"

	"github.com/itchyny/gojq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testState = `{
	"siteTitle": "Home", "gridPower": -1200.5, "pvPower": 3000, "currents": [1.5, 2, 3],
	"loadpoints": [
		{"title": "Garage", "chargePower": 1400, "mode": "pv", "charging": true, "vehicleSoc": 55, "time": "2026-12-27T10:00:00Z"},
		{"title": "Carport", "chargePower": 0, "mode": "off", "charging": false, "vehicleSoc": null, "time": "2026-12-27T11:00:00Z"}
	],
	"vehicles": {"ev": {"title": "EV", "capacity": 50}, "bike": {"title": "Bike", "capacity": 1}}
}`

// TestQueryLimited ensures supported queries give the same result as without limits
func TestQueryLimited(t *testing.T) {
	for _, q := range []string{
		`.`,
		`.siteTitle`,
		`."siteTitle"`,
		`.["siteTitle"]`,
		`.loadpoints[0].chargePower`,
		`.loadpoints[-1:][0]["title"]`,
		`.missing?.foo // "none"`,
		`.apiReady|select(.) // 0`,
		`[.loadpoints[].chargePower] | add`,
		`[.loadpoints[] | select(.charging) | .title] | join(", ")`,
		`.loadpoints | map({title, power: (.chargePower / 1000), "soc": .vehicleSoc, (.mode): 1, "x\(.mode)": 2})`,
		`.gridPower as $g | .loadpoints | map(.chargePower + $g)`,
		`. as {loadpoints: [{title: $t}], $siteTitle} | [$t, $siteTitle]`,
		`"Grid \(.gridPower) W, \(.loadpoints | length) loadpoints, \("nested \(1 + 1)")"`,
		`@json "a \(.currents) b \("c")"`,
		`.currents | @csv, @text | select(contains("[")|not)`,
		`.loadpoints[0] | "\(.title)" | @base64`,
		`if .gridPower < 0 then "export" elif .gridPower == 0 then "none" else "import" end`,
		`try error("x") catch .`,
		`reduce .loadpoints[] as $lp (0; . + $lp.chargePower)`,
		`[foreach .currents[] as $c (0; . + $c; [$c, .])]`,
		`.vehicles | to_entries | map(select(.value.capacity > 10)) | from_entries`,
		`.vehicles | with_entries({key, value: .value.title})`,
		`.vehicles | map_values(.capacity * 1000)`,
		`.loadpoints | sort_by(.chargePower) | map(.title)`,
		`.loadpoints | max_by(.chargePower).title`,
		`[.loadpoints | group_by(.mode)[] | length]`,
		`del(.loadpoints[] | select(.mode == "off"))`,
		`del(.loadpoints, .vehicles.ev)`,
		`.loadpoints[] | select(.title | test("^gar"; "i")) | .title`,
		`.loadpoints[0].title | capture("(?<first>.)(?<rest>.*)")`,
		`[.. | numbers] | add | round`,
		`[paths(type == "boolean")]`,
		`[path(..)] | length`,
		`[limit(3; range(10))] | first, last | select(. > 0)`,
		`-(.pvPower) - -1 | tostring | tonumber`,
		`.currents - [2] | reverse | flatten`,
		`{} * {a: 1} + {b: [], c: {}}`,
		`.loadpoints[0].time | fromdate | todate`,
		`.loadpoints[0].time | fromdate | strftime("%H:%M")`,
		`.siteTitle / "o" | length`,
		`any(.loadpoints[]; .charging) and (.pvPower > 1 or false)`,
	} {
		t.Run(q, func(t *testing.T) {
			parse := func() *gojq.Query {
				query, err := gojq.Parse(q)
				require.NoError(t, err)
				return query
			}

			expected, err := QueryContext(t.Context(), parse(), []byte(testState))
			require.NoError(t, err)

			res, err := QueryLimited(t.Context(), parse(), []byte(testState))
			require.NoError(t, err)
			assert.Equal(t, expected, res)
		})
	}
}

func TestQueryLimitedUnsupported(t *testing.T) {
	for _, q := range []string{
		`def f: [f]; f`,
		`.a = 1`,
		`.[500000000] |= 1`,
		`setpath([500000000]; 1)`,
		`"a" * 2000000000`,
		`"a" as $a | $a * 2000000000`,
		`[recurse([., .])]`,
		`[[range(1e5)] | transpose]`,
		`"a" | gsub("a"; "b")`,
		`"a" | test("a{1000}")`,
		`"a" as $re | "a" | test($re)`,
		`"a" | test("\("a")")`,
		`0 | strftime("%1000d" * 100000)`,
		`[limit(1; def f: 1; f)]`,
		`{a: {b: (.c = 1)}}`,
		`. as {a: $x, (setpath([1]; 1)): $y} | $x`,
		`label $x | 1`,
		`$ENV | halt`,
		`_evcc_charge`,
		`[` + strings.Repeat(`.[]|`, maxIterators+1) + `.]`,
	} {
		t.Run(q, func(t *testing.T) {
			query, err := gojq.Parse(q)
			require.NoError(t, err)

			_, err = QueryLimited(t.Context(), query, []byte(`{}`))
			assert.Error(t, err)
			assert.NotErrorIs(t, err, ErrLimit)
		})
	}
}

// TestQueryLimitedMemory ensures that queries are aborted before using too much memory
func TestQueryLimitedMemory(t *testing.T) {
	const (
		// each uses most of the budget
		str  = `reduce range(16) as $_ ("abcdefg"; . + .) as $s | `
		arr  = `[range(50000)] as $a | `
		nest = `reduce range(200) as $_ (0; [.]) | `
	)

	for _, q := range []string{str, arr, nest} {
		query, err := gojq.Parse(q + "1")
		require.NoError(t, err)
		_, err = QueryLimited(t.Context(), query, []byte(`{}`))
		require.NoError(t, err, q)
	}

	state := `{"list": [` + strings.Repeat(testState+",", 50) + testState + `]}`

	for _, q := range []string{
		`[range(1e9)]`,
		`[range(1e9) | {}]`,
		`[range(1e9) | tostring]`,
		`reduce range(1e9) as $i (0; [.])`,
		`last(range(1e9))`,
		`reduce range(100) as $_ ("a"; . + .)`,
		`reduce range(100) as $_ ([1]; . + .)`,
		`reduce range(100) as $_ ("a"; "\(.)\(.)")`,
		`reduce range(100) as $_ (9; . * .) | tostring`,
		`reduce range(100) as $_ (99999999999999999999; . * .) | tostring`,
		`reduce range(60) as $_ (.; {a: ., b: .}) | . == {a: .a, b: .b}`,
		`reduce range(60) as $_ (.; [., .]) | tojson`,
		`reduce range(60) as $_ (.; try [., .] catch .) | tojson`,
		`reduce range(1e6) as $_ (.; try error("\(.)") catch .)`,
		`"a"` + strings.Repeat("|.+.", 1000),
		`.` + strings.Repeat("|[.,.]", 1000),
		`[` + strings.Repeat("(.,.)|", 1000) + `.]`,
		`[.. | tojson | . + .]`,
		`. as $r | [.. | $r] | tojson`,
		`. as $r | [.. | [$r]]`,
		`[..|..|..|..|..]`,
		str + `$s | split("")`,
		str + `$s / "" | join("` + strings.Repeat("x", maxLiteral) + `")`,
		str + `$s | indices("a")`,
		str + `[range(1000) | $s + "a"]`,
		str + `"` + strings.Repeat(`\($s)`, 1000) + `"`,
		str + `[range(1000) | $s] | add`,
		str + `[range(1000) | $s] | join(",")`,
		str + `[$s | capture("(?<a>.*)(?<b>.*)")]`,
		str + `$s | test("` + strings.Repeat("()", 60) + strings.Repeat("a?", 60) + `b")`,
		arr + strings.Repeat(`$a[] as $_ | `, maxIterators-4) + `1`,
		arr + `[$a[] | $a[]]`,
		arr + `[$a[] | {a: $a}]`,
		arr + `$a | map($a[])`,
		arr + `[range(1000) | first($a[])] | length`,
		arr + `[$a | to_entries]`,
		nest + `[paths]`,
		nest + `[range(1000) as $_ | path(..)]`,
		`.list | map_values([., .] | tojson)`,
		`[range(1e6)|now|todate]`,
	} {
		t.Run(q[:min(len(q), 80)], func(t *testing.T) {
			query, err := gojq.Parse(q)
			require.NoError(t, err)

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			stop, peak := make(chan struct{}), make(chan uint64)
			go func() {
				s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
				metrics.Read(s)
				base, res := s[0].Value.Uint64(), uint64(0)
				for {
					metrics.Read(s)
					if n := s[0].Value.Uint64(); n > base {
						res = max(res, n-base)
					}
					select {
					case <-stop:
						peak <- res
						return
					case <-time.After(time.Millisecond):
					}
				}
			}()

			start := time.Now()
			_, err = QueryLimited(ctx, query, []byte(state))
			close(stop)
			mem := <-peak

			t.Logf("%d MiB, %v, %v", mem>>20, time.Since(start).Round(time.Millisecond), err)
			assert.Less(t, mem>>20, uint64(300))
			assert.NoError(t, ctx.Err())
		})
	}
}

// TestLimiterPollsContext ensures that gojq polls the context, which the step limit relies on
func TestLimiterPollsContext(t *testing.T) {
	query, err := gojq.Parse(`last(range(1e9))`)
	require.NoError(t, err)

	_, err = QueryLimited(t.Context(), query, []byte(`{}`))
	require.ErrorIs(t, err, ErrLimit)
}
