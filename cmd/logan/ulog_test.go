package main

import (
	"math"
	"testing"
)

func TestQuatRollPitch(t *testing.T) {
	half := func(deg float64) float64 { return deg * math.Pi / 360 }

	tests := []struct {
		name      string
		value     any
		wantRoll  float64
		wantPitch float64
		wantOK    bool
	}{
		{
			name:   "единичный кватернион",
			value:  []any{1.0, 0.0, 0.0, 0.0},
			wantOK: true,
		},
		{
			name:     "крен 10 градусов",
			value:    []any{math.Cos(half(10)), math.Sin(half(10)), 0.0, 0.0},
			wantRoll: 10,
			wantOK:   true,
		},
		{
			name:      "тангаж 5 градусов",
			value:     []any{math.Cos(half(5)), 0.0, math.Sin(half(5)), 0.0},
			wantPitch: 5,
			wantOK:    true,
		},
		{
			name:   "не массив",
			value:  1.23,
			wantOK: false,
		},
		{
			name:   "мало элементов",
			value:  []any{1.0, 0.0},
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			roll, pitch, ok := quatRollPitch(tc.value)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, хотели %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if math.Abs(roll-tc.wantRoll) > 1e-6 {
				t.Errorf("roll = %v, хотели %v", roll, tc.wantRoll)
			}
			if math.Abs(pitch-tc.wantPitch) > 1e-6 {
				t.Errorf("pitch = %v, хотели %v", pitch, tc.wantPitch)
			}
		})
	}
}

func TestFormatValue(t *testing.T) {
	tests := []struct {
		value any
		want  string
	}{
		{12.41, "12.41"},
		{int64(-7), "-7"},
		{uint64(1700000000000000), "1700000000000000"},
		{true, "true"},
		{"PX4", "PX4"},
		{[]any{0.1, 0.2, 0.3}, "[0.1, 0.2, 0.3]"},
	}

	for _, tc := range tests {
		if got := formatValue(tc.value); got != tc.want {
			t.Errorf("formatValue(%#v) = %q, хотели %q", tc.value, got, tc.want)
		}
	}
}
