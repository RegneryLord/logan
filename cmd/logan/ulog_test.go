package main

import "testing"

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
