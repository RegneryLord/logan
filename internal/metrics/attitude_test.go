package metrics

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
			roll, pitch, ok := QuatRollPitch(tc.value)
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

func TestNormalizeAngleDelta(t *testing.T) {
	tests := []struct {
		delta float64
		want  float64
	}{
		{10, 10},
		{-10, -10},
		{190, -170},
		{-190, 170},
		{540, 180},
		{-540, 180},
	}

	for _, tc := range tests {
		if got := normalizeAngleDelta(tc.delta); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("normalizeAngleDelta(%v) = %v, хотели %v", tc.delta, got, tc.want)
		}
	}
}
