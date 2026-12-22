package export

import (
	"testing"
	"time"
)

func TestNormalizeValue_NilPointer(t *testing.T) {
	var nilPtr *float64
	if got := normalizeValue(nilPtr, 3); got != nil {
		t.Errorf("Expected nil for nil pointer, got: %v", got)
	}
}

func TestNormalizeValue_ZeroTime(t *testing.T) {
	if got := normalizeValue(time.Time{}, 3); got != nil {
		t.Errorf("Expected nil for zero time, got: %v", got)
	}
}

func TestNormalizeValue_Rounding(t *testing.T) {
	if got := normalizeValue(1.23456789, 4); got != 1.2346 {
		t.Errorf("Expected 1.2346, got: %v", got)
	}
	if got := normalizeValue(42.5, 0); got != 43.0 {
		t.Errorf("Expected 43, got: %v", got)
	}
}

type rowRecorder struct {
	RowWriter
	rows [][]any
}

func (r *rowRecorder) Write(row []any) error {
	r.rows = append(r.rows, row)
	return nil
}

func TestWriteRow_Percent(t *testing.T) {
	share, empty := 0.123456, (*float64)(nil)
	row := struct {
		Share *float64 `format:"percent"`
		Empty *float64 `format:"percent"`
	}{&share, empty}

	var r rowRecorder
	if err := writeRow(&r, row); err != nil {
		t.Fatal(err)
	}
	if got := r.rows[0]; got[0] != 12.3456 || got[1] != nil {
		t.Errorf("Expected [12.3456 <nil>], got: %v", got)
	}
}
