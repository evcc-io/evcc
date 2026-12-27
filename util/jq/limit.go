package jq

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/itchyny/gojq"
)

const (
	maxSteps     = 1e6     // interpreter steps, bounds loops, generators and the interpreter stacks
	maxSize      = 4 << 20 // accumulated size of all values created by the query
	maxIterators = 64      // iterators can be nested and each holds a copy of its elements
	maxLiteral   = 256     // length of patterns, formats and separators
)

// ErrLimit indicates that a query exceeds the evaluation limits
var ErrLimit = errors.New("query exceeds evaluation limits")

// limiter is a context that is done once the evaluation limits are exceeded.
// It relies on gojq polling Done before every interpreter step.
type limiter struct {
	context.Context
	steps, size int
	exceeded    chan struct{}
}

func newLimiter(ctx context.Context) *limiter {
	l := &limiter{Context: ctx, steps: maxSteps, size: maxSize, exceeded: make(chan struct{})}
	close(l.exceeded)
	return l
}

func (l *limiter) Done() <-chan struct{} {
	if l.steps--; l.steps < 0 || l.size < 0 {
		return l.exceeded
	}
	return l.Context.Done()
}

func (l *limiter) Err() error {
	if l.steps < 0 || l.size < 0 {
		return ErrLimit
	}
	return l.Context.Err()
}

// charge deducts the size of v. Shared references count each time, since builtins expand them.
func (l *limiter) charge(v any) {
	switch v := v.(type) {
	case string:
		l.size -= 64 + 4*len(v)
	case json.Number:
		l.size -= 4 * len(v)
	case *big.Int:
		l.size -= 8 * v.BitLen() // conversion to decimal needs a multiple of the size
	case []any:
		l.size -= 64 * (1 + len(v))
		for _, e := range v {
			if l.size < 0 {
				return
			}
			l.charge(e)
		}
	case map[string]any:
		l.size -= 128 * (1 + len(v))
		for k, e := range v {
			if l.size < 0 {
				return
			}
			l.size -= len(k)
			l.charge(e)
		}
	}
}

const (
	chargeFunc    = "_evcc_charge"
	notStringFunc = "_evcc_notstring"
)

func (l *limiter) options() []gojq.CompilerOption {
	return []gojq.CompilerOption{
		gojq.WithFunction(chargeFunc, 0, 0, func(v any, _ []any) any {
			if l.charge(v); l.size < 0 {
				return ErrLimit
			}
			return v
		}),
		gojq.WithFunction(notStringFunc, 0, 0, func(v any, _ []any) any {
			if _, ok := v.(string); ok {
				return errors.New("string repetition is not supported")
			}
			return v
		}),
	}
}

// kind describes how a builtin is handled
type kind int

const (
	pass    kind = iota + 1 // result is a scalar or part of the operands, usable as path
	charge                  // result is charged
	literal                 // as charge, arguments must be short string literals
	pattern                 // as literal, without counted repetition which expands when compiled
)

// builtins are the supported functions. Their memory use must be linear in the size of the operands.
// Not suitable are e.g. setpath (array index), gsub (product of sizes) or recurse/1 (retained iterators).
var builtins = func() map[string]kind {
	res := make(map[string]kind)
	for k, names := range map[kind][]string{
		pass: {
			"empty/0", "error/0", "error/1", "not/0", "select/1", "recurse/0", "values/0", "nulls/0",
			"booleans/0", "numbers/0", "strings/0", "arrays/0", "objects/0", "iterables/0", "scalars/0",
			"finites/0", "normals/0", "first/0", "first/1", "last/0", "last/1", "nth/1", "nth/2",
			"limit/2", "skip/2", "getpath/1", "range/1", "range/2", "range/3", "isempty/1",
			"any/0", "any/1", "any/2", "all/0", "all/1", "all/2", "IN/1", "IN/2",
			"length/0", "utf8bytelength/0", "type/0", "has/1", "in/1", "contains/1", "inside/1",
			"startswith/1", "endswith/1", "index/1", "rindex/1", "min/0", "max/0", "min_by/1", "max_by/1",
			"infinite/0", "nan/0", "isinfinite/0", "isnan/0", "isnormal/0", "now/0", "mktime/0",
			"floor/0", "ceil/0", "round/0", "trunc/0", "rint/0", "nearbyint/0", "fabs/0", "sqrt/0", "cbrt/0",
			"exp/0", "exp2/0", "exp10/0", "log/0", "log2/0", "log10/0", "pow/2", "atan2/2", "fmin/2", "fmax/2",
			"fmod/2", "sin/0", "cos/0", "tan/0", "asin/0", "acos/0", "atan/0",
		},
		charge: {
			"abs/0", "add/0", "map/1", "map_values/1", "keys/0", "keys_unsorted/0", "to_entries/0",
			"from_entries/0", "with_entries/1", "sort/0", "sort_by/1", "group_by/1", "unique/0", "unique_by/1",
			"reverse/0", "flatten/0", "flatten/1", "indices/1", "toarray/0", "paths/0", "paths/1", "path/1",
			"del/1", "delpaths/1", "tostring/0", "tonumber/0", "tojson/0", "split/1", "ltrimstr/1",
			"rtrimstr/1", "trimstr/1", "trim/0", "ltrim/0", "rtrim/0", "ascii_downcase/0", "ascii_upcase/0",
			"gmtime/0", "localtime/0", "todate/0", "fromdate/0", "todateiso8601/0", "fromdateiso8601/0",
		},
		literal: {"join/1", "strftime/1", "strflocaltime/1", "strptime/1"},
		pattern: {"test/1", "test/2", "match/1", "capture/1"},
	} {
		for _, name := range names {
			res[name] = k
		}
	}
	return res
}()

// restrictor rewrites a query such that all values it creates are charged
type restrictor struct {
	iterators int
}

func call(name string) *gojq.Query {
	return &gojq.Query{Term: &gojq.Term{Type: gojq.TermTypeFunc, Func: &gojq.Func{Name: name}}}
}

func pipe(q *gojq.Query, name string) *gojq.Query {
	return &gojq.Query{Left: q, Op: gojq.OpPipe, Right: call(name)}
}

func (r *restrictor) queries(qs ...*gojq.Query) error {
	for _, q := range qs {
		if err := r.query(q); err != nil {
			return err
		}
	}
	return nil
}

func (r *restrictor) query(q *gojq.Query) error {
	if q == nil {
		return nil
	}

	if q.Meta != nil || len(q.Imports) > 0 || len(q.FuncDefs) > 0 {
		return errors.New("definitions are not supported")
	}

	if q.Term != nil {
		return r.term(q.Term)
	}

	if err := r.queries(q.Left, q.Right); err != nil {
		return err
	}

	if err := r.patterns(q.Patterns); err != nil {
		return err
	}

	switch q.Op {
	case gojq.OpPipe, gojq.OpComma, gojq.OpAlt, gojq.OpAnd, gojq.OpOr, gojq.OpMod,
		gojq.OpEq, gojq.OpNe, gojq.OpGt, gojq.OpLt, gojq.OpGe, gojq.OpLe:

	case gojq.OpMul:
		q.Left, q.Right = pipe(q.Left, notStringFunc), pipe(q.Right, notStringFunc)
		fallthrough

	case gojq.OpAdd, gojq.OpSub, gojq.OpDiv:
		inner := *q
		*q = *pipe(&inner, chargeFunc)

	default:
		return fmt.Errorf("operator %s is not supported", q.Op)
	}

	return nil
}

func (r *restrictor) term(t *gojq.Term) error {
	for _, s := range t.SuffixList {
		if s.Iter {
			r.iterators++
		}
		if err := r.index(s.Index); err != nil {
			return err
		}
	}

	var charged bool

	switch t.Type {
	case gojq.TermTypeIdentity, gojq.TermTypeNull, gojq.TermTypeTrue, gojq.TermTypeFalse, gojq.TermTypeNumber:

	case gojq.TermTypeRecurse:
		r.iterators++

	case gojq.TermTypeIndex:
		if err := r.index(t.Index); err != nil {
			return err
		}

	case gojq.TermTypeFunc:
		k, err := r.function(t.Func)
		if err != nil {
			return err
		}
		charged = k != pass

	case gojq.TermTypeObject:
		for _, kv := range t.Object.KeyVals {
			if err := r.string(kv.KeyString); err != nil {
				return err
			}
			if err := r.queries(kv.KeyQuery, kv.Val); err != nil {
				return err
			}
		}
		charged = true

	case gojq.TermTypeArray:
		if err := r.query(t.Array.Query); err != nil {
			return err
		}
		charged = true

	case gojq.TermTypeUnary:
		if err := r.term(t.Unary.Term); err != nil {
			return err
		}
		charged = true

	case gojq.TermTypeFormat, gojq.TermTypeString:
		if err := r.string(t.Str); err != nil {
			return err
		}
		charged = t.Str == nil || len(t.Str.Queries) > 0

	case gojq.TermTypeIf:
		if err := r.queries(t.If.Cond, t.If.Then, t.If.Else); err != nil {
			return err
		}
		for _, e := range t.If.Elif {
			if err := r.queries(e.Cond, e.Then); err != nil {
				return err
			}
		}

	case gojq.TermTypeTry:
		if err := r.queries(t.Try.Body, t.Try.Catch); err != nil {
			return err
		}

	case gojq.TermTypeReduce:
		if err := r.patterns(t.Reduce.Patterns); err != nil {
			return err
		}
		if err := r.queries(t.Reduce.Query, t.Reduce.Start, t.Reduce.Update); err != nil {
			return err
		}

	case gojq.TermTypeForeach:
		if err := r.patterns(t.Foreach.Patterns); err != nil {
			return err
		}
		if err := r.queries(t.Foreach.Query, t.Foreach.Start, t.Foreach.Update, t.Foreach.Extract); err != nil {
			return err
		}

	case gojq.TermTypeQuery:
		if err := r.query(t.Query); err != nil {
			return err
		}

	default:
		return fmt.Errorf("%s is not supported", t)
	}

	if r.iterators > maxIterators {
		return errors.New("too many iterators")
	}

	if charged {
		inner := *t
		inner.SuffixList = nil
		*t = gojq.Term{
			Type:       gojq.TermTypeQuery,
			Query:      pipe(&gojq.Query{Term: &inner}, chargeFunc),
			SuffixList: t.SuffixList,
		}
	}

	return nil
}

func (r *restrictor) function(f *gojq.Func) (kind, error) {
	if f.Name[0] == '$' {
		return pass, nil
	}

	name := fmt.Sprintf("%s/%d", f.Name, len(f.Args))
	k, ok := builtins[name]
	if !ok {
		return 0, fmt.Errorf("function %s is not supported", name)
	}

	r.iterators++ // most builtins with arguments iterate

	if k == literal || k == pattern {
		for _, arg := range f.Args {
			if !isLiteral(arg, k == pattern) {
				return 0, fmt.Errorf("function %s requires short and simple string literals", name)
			}
		}
		return k, nil
	}

	return k, r.queries(f.Args...)
}

func isLiteral(q *gojq.Query, pattern bool) bool {
	if q.Term == nil || q.Term.Type != gojq.TermTypeString || len(q.Term.SuffixList) > 0 || len(q.Term.Str.Queries) > 0 {
		return false
	}

	s := q.Term.Str.Str
	return len(s) <= maxLiteral && !(pattern && strings.Contains(s, "{"))
}

func (r *restrictor) index(i *gojq.Index) error {
	if i == nil {
		return nil
	}
	if err := r.string(i.Str); err != nil {
		return err
	}
	return r.queries(i.Start, i.End)
}

// string charges the interpolated values before they are concatenated
func (r *restrictor) string(s *gojq.String) error {
	if s == nil {
		return nil
	}
	for i, q := range s.Queries {
		if q.Term != nil && q.Term.Str != nil {
			continue // literal part
		}
		if err := r.query(q); err != nil {
			return err
		}
		s.Queries[i] = &gojq.Query{Term: &gojq.Term{Type: gojq.TermTypeQuery, Query: pipe(q, chargeFunc)}}
	}
	return nil
}

func (r *restrictor) patterns(ps []*gojq.Pattern) error {
	for _, p := range ps {
		if p == nil {
			continue
		}
		if err := r.patterns(p.Array); err != nil {
			return err
		}
		for _, o := range p.Object {
			if err := r.string(o.KeyString); err != nil {
				return err
			}
			if err := r.query(o.KeyQuery); err != nil {
				return err
			}
			if err := r.patterns([]*gojq.Pattern{o.Val}); err != nil {
				return err
			}
		}
	}
	return nil
}
