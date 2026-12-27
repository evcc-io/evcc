package jq

import (
	"errors"
	"fmt"

	"github.com/itchyny/gojq"
)

// functions are the supported functions. Results are part of the input or not larger than it.
var functions = map[string]bool{
	"select/1": true, "map/1": true, "empty/0": true, "not/0": true,
	"length/0": true, "type/0": true, "add/0": true, "min/0": true, "max/0": true, "any/0": true, "all/0": true,
	"round/0": true, "floor/0": true, "ceil/0": true, "abs/0": true,
	"has/1": true, "startswith/1": true, "endswith/1": true,
}

// Validate ensures that query only selects from its input. Results never overlap and at most
// one array is created, hence memory use is linear in the size of the input.
func Validate(query *gojq.Query) error {
	if err := new(validator).query(query, true); err != nil {
		return fmt.Errorf("jq: %w", err)
	}
	return nil
}

type validator struct {
	collected bool
}

// query validates q. Without iterate, q must not have multiple results since these would be combined.
func (v *validator) query(q *gojq.Query, iterate bool) error {
	if q.Meta != nil || len(q.Imports) > 0 || len(q.FuncDefs) > 0 || len(q.Patterns) > 0 {
		return errors.New("definitions and variables are not supported")
	}

	if q.Term != nil {
		return v.term(q.Term, iterate)
	}

	switch q.Op {
	case gojq.OpPipe, gojq.OpAlt:
	case gojq.OpAnd, gojq.OpOr, gojq.OpEq, gojq.OpNe, gojq.OpGt, gojq.OpLt, gojq.OpGe, gojq.OpLe:
		iterate = false
	default:
		return fmt.Errorf("operator %s is not supported", q.Op)
	}

	if err := v.query(q.Left, iterate); err != nil {
		return err
	}
	return v.query(q.Right, iterate)
}

func (v *validator) term(t *gojq.Term, iterate bool) error {
	for _, s := range t.SuffixList {
		if s.Iter && !iterate {
			return errors.New("iterating in conditions is not supported")
		}
		if s.Index != nil && !literalIndex(s.Index) {
			return errors.New("index must be a literal")
		}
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
		return v.query(t.Query, iterate)

	case gojq.TermTypeArray:
		if t.Array.Query == nil {
			return nil
		}
		return v.collect(t.Array.Query, iterate)

	case gojq.TermTypeIf:
		return v.condition(t.If, iterate)

	case gojq.TermTypeFunc:
		return v.function(t.Func, iterate)

	default:
		if !literalTerm(t) {
			return fmt.Errorf("%s is not supported", t)
		}
		return nil
	}
}

func (v *validator) collect(q *gojq.Query, iterate bool) error {
	if v.collected || !iterate {
		return errors.New("only a single array is supported")
	}
	v.collected = true
	return v.query(q, true)
}

func (v *validator) condition(c *gojq.If, iterate bool) error {
	if err := v.query(c.Cond, false); err != nil {
		return err
	}
	if err := v.query(c.Then, iterate); err != nil {
		return err
	}
	for _, e := range c.Elif {
		if err := v.query(e.Cond, false); err != nil {
			return err
		}
		if err := v.query(e.Then, iterate); err != nil {
			return err
		}
	}
	if c.Else == nil {
		return nil
	}
	return v.query(c.Else, iterate)
}

func (v *validator) function(f *gojq.Func, iterate bool) error {
	name := fmt.Sprintf("%s/%d", f.Name, len(f.Args))
	if !functions[name] {
		return fmt.Errorf("function %s is not supported", name)
	}

	switch f.Name {
	case "select":
		return v.query(f.Args[0], false)
	case "map":
		return v.collect(f.Args[0], iterate)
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

func literalTerm(t *gojq.Term) bool {
	switch t.Type {
	case gojq.TermTypeNull, gojq.TermTypeTrue, gojq.TermTypeFalse, gojq.TermTypeNumber:
		return true
	case gojq.TermTypeString:
		return t.Str.Queries == nil
	case gojq.TermTypeUnary:
		return t.Unary.Term.Type == gojq.TermTypeNumber && len(t.Unary.Term.SuffixList) == 0
	default:
		return false
	}
}
