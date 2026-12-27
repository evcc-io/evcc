package jq

import (
	"errors"
	"fmt"
	"strings"

	"github.com/itchyny/gojq"
)

// functions are the supported functions. Results are part of the input or not larger than it.
var functions = map[string]bool{
	"select/1": true, "map/1": true, "empty/0": true, "not/0": true,
	"length/0": true, "type/0": true, "add/0": true, "min/0": true, "max/0": true, "any/0": true, "all/0": true,
	"round/0": true, "floor/0": true, "ceil/0": true, "abs/0": true,
	"has/1": true, "startswith/1": true, "endswith/1": true,
}

const (
	maxCopies  = 64  // object fields, aggregations and calculations, each can be as large as the input
	maxLiteral = 128 // literals are repeated for each result
	maxNumber  = 20  // longer integers have arbitrary precision
)

// Validate ensures that query only selects from its input. Each object field, or the query itself, creates
// at most one array from parts that do not overlap. Memory use is bounded by copies times size of the input.
func Validate(query *gojq.Query) error {
	if err := new(validator).query(query, scope{iterate: true, object: true, collected: new(bool)}); err != nil {
		return fmt.Errorf("jq: %w", err)
	}
	return nil
}

type validator struct {
	copies int
}

type scope struct {
	iterate   bool  // multiple results are allowed, otherwise these would be combined
	object    bool  // objects are allowed, only as part of the result since their fields may overlap
	collected *bool // an array has been created
}

func (v *validator) query(q *gojq.Query, s scope) error {
	if q.Meta != nil || len(q.Imports) > 0 || len(q.FuncDefs) > 0 || len(q.Patterns) > 0 {
		return errors.New("definitions and variables are not supported")
	}

	if q.Term != nil {
		return v.term(q.Term, s)
	}

	left := s

	switch q.Op {
	case gojq.OpPipe:
		left.object = false
	case gojq.OpAlt:
	case gojq.OpAnd, gojq.OpOr, gojq.OpEq, gojq.OpNe, gojq.OpGt, gojq.OpLt, gojq.OpGe, gojq.OpLe:
		s = s.single()
		left = s
	case gojq.OpAdd, gojq.OpSub, gojq.OpDiv, gojq.OpMod:
		// with a number, other types than numbers are an error instead of being combined
		if !numeric(q.Left) && !numeric(q.Right) {
			return fmt.Errorf("operator %s requires a number, use (x + 0) to ensure it", q.Op)
		}
		s.object = false
		if !number(q.Left) && !number(q.Right) {
			// integers can double, limit their length
			if err := v.copy(1); err != nil {
				return err
			}
			s = s.single()
		}
		left = s
	default:
		return fmt.Errorf("operator %s is not supported", q.Op)
	}

	if err := v.query(q.Left, left); err != nil {
		return err
	}
	return v.query(q.Right, s)
}

func (v *validator) term(t *gojq.Term, s scope) error {
	for _, suffix := range t.SuffixList {
		if suffix.Iter && !s.iterate {
			return errors.New("iterating is only supported in arrays and results")
		}
		if suffix.Index != nil && !literalIndex(suffix.Index) {
			return errors.New("index must be a literal")
		}
	}

	if len(t.SuffixList) > 0 {
		s.object = false
	}

	switch t.Type {
	case gojq.TermTypeIdentity:
		return nil

	case gojq.TermTypeIndex:
		if !literalIndex(t.Index) {
			return errors.New("index must be a literal")
		}
		return nil

	case gojq.TermTypeQuery:
		return v.query(t.Query, s)

	case gojq.TermTypeArray:
		if t.Array.Query == nil {
			return nil
		}
		return v.collect(t.Array.Query, s)

	case gojq.TermTypeObject:
		return v.object(t.Object, s)

	case gojq.TermTypeIf:
		return v.condition(t.If, s)

	case gojq.TermTypeFunc:
		return v.function(t.Func, s)

	default:
		if !literalTerm(t) {
			return fmt.Errorf("%.50s is not supported", t)
		}
		return nil
	}
}

func (v *validator) collect(q *gojq.Query, s scope) error {
	if *s.collected {
		return errors.New("only a single array per query or object field is supported")
	}
	*s.collected = true
	s.iterate = true
	return v.query(q, s)
}

func (v *validator) copy(n int) error {
	if v.copies += n; v.copies > maxCopies {
		return fmt.Errorf("more than %d object fields, aggregations and calculations are not supported", maxCopies)
	}
	return nil
}

func (v *validator) object(o *gojq.Object, s scope) error {
	if !s.object {
		return errors.New("objects are only supported as result")
	}

	if err := v.copy(len(o.KeyVals)); err != nil {
		return err
	}

	for _, kv := range o.KeyVals {
		if kv.KeyQuery != nil || strings.HasPrefix(kv.Key, "$") || (kv.KeyString != nil && kv.KeyString.Queries != nil) {
			return errors.New("object key must be a literal")
		}
		if kv.Val == nil {
			continue
		}
		if err := v.query(kv.Val, scope{object: true, collected: new(bool)}); err != nil {
			return err
		}
	}
	return nil
}

// single is the scope of conditions
func (s scope) single() scope {
	s.iterate, s.object = false, false
	return s
}

func (v *validator) condition(c *gojq.If, s scope) error {
	if err := v.query(c.Cond, s.single()); err != nil {
		return err
	}
	if err := v.query(c.Then, s); err != nil {
		return err
	}
	for _, e := range c.Elif {
		if err := v.query(e.Cond, s.single()); err != nil {
			return err
		}
		if err := v.query(e.Then, s); err != nil {
			return err
		}
	}
	if c.Else == nil {
		return nil
	}
	return v.query(c.Else, s)
}

func (v *validator) function(f *gojq.Func, s scope) error {
	name := fmt.Sprintf("%s/%d", f.Name, len(f.Args))
	if !functions[name] {
		return fmt.Errorf("function %s is not supported", name)
	}

	switch f.Name {
	case "select":
		return v.query(f.Args[0], s.single())
	case "add", "any", "all":
		return v.copy(1)
	case "map":
		return v.collect(f.Args[0], s)
	}

	for _, arg := range f.Args {
		if !literal(arg) {
			return fmt.Errorf("function %s requires a literal", name)
		}
	}
	return nil
}

func literalIndex(i *gojq.Index) bool {
	return (i.Str == nil || i.Str.Queries == nil) &&
		(i.Start == nil || literal(i.Start)) && (i.End == nil || literal(i.End))
}

func literal(q *gojq.Query) bool {
	return q.Term != nil && len(q.Term.SuffixList) == 0 && literalTerm(q.Term)
}

func number(q *gojq.Query) bool {
	return literal(q) && (q.Term.Type == gojq.TermTypeNumber || q.Term.Type == gojq.TermTypeUnary)
}

// numeric returns true if a valid query can only result in numbers
func numeric(q *gojq.Query) bool {
	if q.Term == nil {
		switch q.Op {
		case gojq.OpAdd, gojq.OpSub, gojq.OpDiv, gojq.OpMod:
			return true
		case gojq.OpPipe:
			return numeric(q.Right)
		default:
			return false
		}
	}

	if len(q.Term.SuffixList) > 0 {
		return false
	}

	switch q.Term.Type {
	case gojq.TermTypeQuery:
		return numeric(q.Term.Query)
	case gojq.TermTypeFunc:
		return q.Term.Func.Name == "length"
	default:
		return number(q)
	}
}

func literalTerm(t *gojq.Term) bool {
	switch t.Type {
	case gojq.TermTypeNull, gojq.TermTypeTrue, gojq.TermTypeFalse:
		return true
	case gojq.TermTypeNumber:
		return len(t.Number) <= maxNumber
	case gojq.TermTypeString:
		return t.Str.Queries == nil && len(t.Str.Str) <= maxLiteral
	case gojq.TermTypeUnary:
		return t.Unary.Term.Type == gojq.TermTypeNumber && len(t.Unary.Term.SuffixList) == 0 && literalTerm(t.Unary.Term)
	default:
		return false
	}
}
