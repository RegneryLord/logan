package metrics

import (
	"math"
	"strings"
	"testing"
	"time"

	"logan/internal/parser"
)

func TestDetectAnomaliesNone(t *testing.T) {
	summary := Summary{
		MinVoltage:     12.1,
		MaxTemperature: 45,
		MaxAngularRate: 120,
		MaxOverload:    1.6,
	}

	if got := DetectAnomalies(summary); len(got) != 0 {
		t.Fatalf("ожидали отсутствие аномалий, получили %v", got)
	}

	// Нули означают отсутствие данных и не должны давать ложных срабатываний.
	if got := DetectAnomalies(Summary{}); len(got) != 0 {
		t.Fatalf("нулевая сводка дала аномалии: %v", got)
	}
}

func TestDetectAnomaliesEachKind(t *testing.T) {
	tests := []struct {
		name    string
		summary Summary
		want    AnomalyType
		text    string
	}{
		{
			name:    "просадка напряжения",
			summary: Summary{MinVoltage: 9.8},
			want:    AnomalyLowVoltage,
			text:    "9.80 В",
		},
		{
			name:    "перегрев",
			summary: Summary{MaxTemperature: 91.5},
			want:    AnomalyOverheat,
			text:    "91.5 °C",
		},
		{
			name:    "резкий манёвр",
			summary: Summary{MaxAngularRate: 450},
			want:    AnomalySharpManeuver,
			text:    "450 °/с",
		},
		{
			name:    "перегрузка",
			summary: Summary{MaxOverload: 5.2},
			want:    AnomalyOverload,
			text:    "5.2 g",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectAnomalies(tc.summary)
			if len(got) != 1 {
				t.Fatalf("аномалий %d, хотели 1: %v", len(got), got)
			}
			if got[0].Type != tc.want {
				t.Errorf("Type = %q, хотели %q", got[0].Type, tc.want)
			}
			if !strings.Contains(got[0].Description, tc.text) {
				t.Errorf("описание %q не содержит %q", got[0].Description, tc.text)
			}
			if strings.Contains(got[0].Description, ",") {
				t.Errorf("описание содержит запятую, это ломает хранение через запятую: %q", got[0].Description)
			}
		})
	}
}

func TestDetectAnomaliesOrderAndBoundaries(t *testing.T) {
	all := Summary{
		MinVoltage:     10,
		MaxTemperature: 90,
		MaxAngularRate: 400,
		MaxOverload:    6,
	}
	got := DetectAnomalies(all)
	if len(got) != 4 {
		t.Fatalf("аномалий %d, хотели 4: %v", len(got), got)
	}
	wantOrder := []AnomalyType{
		AnomalyLowVoltage,
		AnomalyOverheat,
		AnomalySharpManeuver,
		AnomalyOverload,
	}
	for i, want := range wantOrder {
		if got[i].Type != want {
			t.Errorf("аномалия %d: Type = %q, хотели %q", i, got[i].Type, want)
		}
	}

	// Ровно на пороге аномалии ещё нет.
	boundary := Summary{
		MinVoltage:     ThresholdLowVoltage,
		MaxTemperature: ThresholdOverheat,
		MaxAngularRate: ThresholdAngularRate,
		MaxOverload:    ThresholdOverloadG,
	}
	if got := DetectAnomalies(boundary); len(got) != 0 {
		t.Errorf("на границе порогов ожидали 0 аномалий, получили %v", got)
	}
}

func TestCalculateDetectsLowVoltage(t *testing.T) {
	base := time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)
	records := []parser.Record{
		{Time: base, Altitude: 10, Speed: 1, Voltage: 12.6},
		{Time: base.Add(time.Second), Altitude: 12, Speed: 2, Voltage: 10.1},
	}

	summary, err := Calculate(records)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if len(summary.Anomalies) != 1 || summary.Anomalies[0].Type != AnomalyLowVoltage {
		t.Fatalf("аномалии = %v, хотели одну low_voltage", summary.Anomalies)
	}
}

func TestCalculateULogMetricsAnomalies(t *testing.T) {
	zeroRoll := []any{1.0, 0.0, 0.0, 0.0}
	half := math.Pi / 4 // 90° по крену
	rolled := []any{math.Cos(half), math.Sin(half), 0.0, 0.0}

	source := &fakeULogSource{
		header: parser.ULogHeader{Timestamp: 1_700_000_000_000_000},
		msgs: []*parser.DecodedMessage{
			decoded("battery_status",
				field("timestamp", uint64(1_000_000)),
				field("voltage_filtered", 9.8),
			),
			decoded("cpu_temp",
				field("timestamp", uint64(1_000_000)),
				field("cpu_temp", 95.0),
			),
			decoded("vehicle_attitude",
				field("timestamp", uint64(1_000_000)),
				field("q", zeroRoll),
			),
			decoded("vehicle_attitude",
				field("timestamp", uint64(1_100_000)),
				field("q", rolled),
			),
			decoded("sensor_accel",
				field("timestamp", uint64(1_100_000)),
				field("x", 0.0), field("y", 0.0), field("z", 50.0),
			),
		},
	}

	summary, err := CalculateULogMetrics(source)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	if len(summary.Anomalies) != 4 {
		t.Fatalf("аномалий %d, хотели 4: %v", len(summary.Anomalies), summary.Anomalies)
	}

	wantOrder := []AnomalyType{
		AnomalyLowVoltage,
		AnomalyOverheat,
		AnomalySharpManeuver,
		AnomalyOverload,
	}
	for i, want := range wantOrder {
		if summary.Anomalies[i].Type != want {
			t.Errorf("аномалия %d: Type = %q, хотели %q", i, summary.Anomalies[i].Type, want)
		}
	}

	if summary.MaxTemperature != 95 {
		t.Errorf("MaxTemperature = %v, хотели 95", summary.MaxTemperature)
	}
	if math.Abs(summary.MaxAngularRate-900) > 1 {
		t.Errorf("MaxAngularRate = %v, хотели около 900", summary.MaxAngularRate)
	}
	if math.Abs(summary.MaxOverload-50/standardGravity) > 1e-6 {
		t.Errorf("MaxOverload = %v, хотели %v", summary.MaxOverload, 50/standardGravity)
	}
}

func TestCalculateULogMetricsNoAnomalies(t *testing.T) {
	source := &fakeULogSource{
		header: parser.ULogHeader{Timestamp: 1_700_000_000_000_000},
		msgs: []*parser.DecodedMessage{
			decoded("battery_status",
				field("timestamp", uint64(1_000_000)),
				field("voltage_filtered", 12.4),
			),
			decoded("sensor_accel",
				field("timestamp", uint64(1_000_000)),
				field("x", 0.0), field("y", 0.0), field("z", 9.8),
			),
		},
	}

	summary, err := CalculateULogMetrics(source)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if len(summary.Anomalies) != 0 {
		t.Errorf("ожидали отсутствие аномалий, получили %v", summary.Anomalies)
	}
}
