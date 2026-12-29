package jq

import (
	"errors"

	"github.com/itchyny/gojq"
)

// options are the functions available in addition to the jq builtins
var options = []gojq.CompilerOption{
	gojq.WithFunction("avg", 0, 0, func(v any, _ []any) any { return avg(v) }),
	gojq.WithFunction("min_window", 1, 1, func(v any, args []any) any {
		return window(v, args[0], func(a, b float64) bool { return a < b })
	}),
	gojq.WithFunction("max_window", 1, 1, func(v any, args []any) any {
		return window(v, args[0], func(a, b float64) bool { return a > b })
	}),
}

// window returns the first best range of n consecutive [start, end, value] slots by average value,
// or null if there is none. Ranges with gaps are ignored.
func window(v, arg any, better func(a, b float64) bool) any {
	n, ok := arg.(int)
	if !ok || n < 1 {
		return errors.New("window requires a positive number of slots")
	}

	if v == nil {
		return nil
	}

	entries, ok := v.([]any)
	if !ok {
		return errors.New("window requires an array of [start, end, value]")
	}

	slots := make([][3]float64, len(entries))
	for i, e := range entries {
		s, ok := e.([]any)
		if !ok || len(s) < 3 {
			return errors.New("window requires an array of [start, end, value]")
		}
		for j := range slots[i] {
			if slots[i][j], ok = s[j].(float64); !ok {
				return errors.New("window requires numbers")
			}
		}
	}

	var (
		res   any
		best  float64
		start int // first slot without gap to the current one
	)

	for i := range slots {
		if i > 0 && slots[i][0] != slots[i-1][1] {
			start = i
		}
		first := i - n + 1
		if first < start {
			continue
		}

		var sum float64
		for _, s := range slots[first : i+1] {
			sum += s[2]
		}

		if avg := sum / float64(n); res == nil || better(avg, best) {
			best = avg
			res = map[string]any{"start": slots[first][0], "end": slots[i][1], "average": avg}
		}
	}

	return res
}

// avg returns the average of an array of numbers, or null if it is empty
func avg(v any) any {
	if v == nil {
		return nil
	}

	values, ok := v.([]any)
	if !ok {
		return errors.New("avg requires an array of numbers")
	}
	if len(values) == 0 {
		return nil
	}

	var sum float64
	for _, v := range values {
		f, ok := v.(float64)
		if !ok {
			return errors.New("avg requires an array of numbers")
		}
		sum += f
	}
	return sum / float64(len(values))
}
