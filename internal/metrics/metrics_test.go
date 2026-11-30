package metrics

import (
	"errors"
	"math"
	"testing"
	"time"

	"logan/internal/parser"
)

// approx сравнивает вещественные значения с допуском.
func approx(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("%s = %v, хотели %v", name, got, want)
	}
}

func TestCalculate(t *testing.T) {
	base := time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)
	at := func(seconds int) time.Time { return base.Add(time.Duration(seconds) * time.Second) }

	tests := []struct {
		name    string
		records []parser.Record
		want    Summary
		wantErr error
	}{
		{
			name: "обычный набор",
			records: []parser.Record{
				{Time: at(0), Altitude: 100, Speed: 10, Voltage: 12.6},
				{Time: at(10), Altitude: 150, Speed: 20, Voltage: 12.2},
				{Time: at(30), Altitude: 120, Speed: 15, Voltage: 12.8},
			},
			want: Summary{
				Records:     3,
				Start:       at(0),
				End:         at(30),
				Duration:    30 * time.Second,
				MaxAltitude: 150,
				MaxSpeed:    20,
				MinVoltage:  12.2,
				AvgSpeed:    15,
			},
		},
		{
			name: "одна запись",
			records: []parser.Record{
				{Time: at(5), Altitude: 42, Speed: 7.5, Voltage: 11.1},
			},
			want: Summary{
				Records:     1,
				Start:       at(5),
				End:         at(5),
				Duration:    0,
				MaxAltitude: 42,
				MaxSpeed:    7.5,
				MinVoltage:  11.1,
				AvgSpeed:    7.5,
			},
		},
		{
			name: "метки времени не по порядку",
			records: []parser.Record{
				{Time: at(60), Altitude: 10, Speed: 1, Voltage: 12},
				{Time: at(0), Altitude: 20, Speed: 2, Voltage: 13},
				{Time: at(120), Altitude: 30, Speed: 3, Voltage: 11},
			},
			want: Summary{
				Records:     3,
				Start:       at(0),
				End:         at(120),
				Duration:    2 * time.Minute,
				MaxAltitude: 30,
				MaxSpeed:    3,
				MinVoltage:  11,
				AvgSpeed:    2,
			},
		},
		{
			name: "средняя скорость считается как среднее",
			records: []parser.Record{
				{Time: at(0), Speed: 10, Voltage: 12},
				{Time: at(1), Speed: 20, Voltage: 12},
				{Time: at(2), Speed: 31, Voltage: 12},
			},
			want: Summary{
				Records:    3,
				Start:      at(0),
				End:        at(2),
				Duration:   2 * time.Second,
				MaxSpeed:   31,
				AvgSpeed:   61.0 / 3.0,
				MinVoltage: 12,
			},
		},
		{
			name:    "пустой срез",
			records: nil,
			wantErr: ErrNoRecords,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Calculate(tc.records)

			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ошибка = %v, хотели %v", err, tc.wantErr)
				}
				if got.Records != 0 || got.Samples != nil {
					t.Errorf("для ошибки ждали нулевую сводку, получили %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("неожиданная ошибка: %v", err)
			}

			if got.Records != tc.want.Records {
				t.Errorf("Records = %d, хотели %d", got.Records, tc.want.Records)
			}
			if !got.Start.Equal(tc.want.Start) {
				t.Errorf("Start = %v, хотели %v", got.Start, tc.want.Start)
			}
			if !got.End.Equal(tc.want.End) {
				t.Errorf("End = %v, хотели %v", got.End, tc.want.End)
			}
			if got.Duration != tc.want.Duration {
				t.Errorf("Duration = %v, хотели %v", got.Duration, tc.want.Duration)
			}
			approx(t, "MaxAltitude", got.MaxAltitude, tc.want.MaxAltitude)
			approx(t, "MaxSpeed", got.MaxSpeed, tc.want.MaxSpeed)
			approx(t, "MinVoltage", got.MinVoltage, tc.want.MinVoltage)
			approx(t, "AvgSpeed", got.AvgSpeed, tc.want.AvgSpeed)
		})
	}
}

// TestCalculateDoesNotMutateRecords проверяет, что расчёт не меняет входные данные.
func TestCalculateDoesNotMutateRecords(t *testing.T) {
	base := time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)
	records := []parser.Record{
		{Time: base, Altitude: 100, Speed: 10, Voltage: 12.6},
		{Time: base.Add(time.Minute), Altitude: 150, Speed: 20, Voltage: 12.2},
	}
	original := append([]parser.Record(nil), records...)

	if _, err := Calculate(records); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	for i := range records {
		if records[i] != original[i] {
			t.Errorf("запись %d изменилась: было %+v, стало %+v", i, original[i], records[i])
		}
	}
}

func TestCalculateBuildsSamples(t *testing.T) {
	base := time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)
	records := []parser.Record{
		{Time: base.Add(10 * time.Second), Altitude: 150, Speed: 20, Voltage: 12.2},
		{Time: base, Altitude: 100, Speed: 10, Voltage: 12.6},
		{Time: base.Add(30 * time.Second), Altitude: 120, Speed: 15, Voltage: 12.8},
	}

	summary, err := Calculate(records)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if len(summary.Samples) != 3 {
		t.Fatalf("точек %d, хотели 3", len(summary.Samples))
	}

	wantOffsets := []time.Duration{0, 10 * time.Second, 30 * time.Second}
	wantAltitudes := []float64{100, 150, 120}
	for i := range summary.Samples {
		if summary.Samples[i].Offset != wantOffsets[i] {
			t.Errorf("точка %d: Offset = %v, хотели %v", i, summary.Samples[i].Offset, wantOffsets[i])
		}
		if summary.Samples[i].Altitude != wantAltitudes[i] {
			t.Errorf("точка %d: Altitude = %v, хотели %v", i, summary.Samples[i].Altitude, wantAltitudes[i])
		}
	}
}

func TestDownsampleKeepsBounds(t *testing.T) {
	samples := make([]Sample, 1000)
	for i := range samples {
		samples[i] = Sample{Offset: time.Duration(i) * time.Second, Altitude: float64(i)}
	}

	got := downsample(samples)
	if len(got) != maxChartSamples {
		t.Fatalf("точек %d, хотели %d", len(got), maxChartSamples)
	}
	if got[0].Offset != 0 {
		t.Errorf("первая точка = %v, хотели 0", got[0].Offset)
	}
	if got[len(got)-1].Offset != 999*time.Second {
		t.Errorf("последняя точка = %v, хотели 999s", got[len(got)-1].Offset)
	}
	for i := 1; i < len(got); i++ {
		if got[i].Offset <= got[i-1].Offset {
			t.Fatalf("точки не по возрастанию на индексе %d", i)
		}
	}
}
