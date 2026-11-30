package metrics

import (
	"errors"
	"io"
	"math"
	"testing"
	"time"

	"logan/internal/parser"
)

// fakeULogSource отдаёт заранее подготовленные сообщения.
type fakeULogSource struct {
	header parser.ULogHeader
	msgs   []*parser.DecodedMessage
	pos    int
	err    error
}

func (f *fakeULogSource) Next() (*parser.DecodedMessage, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.pos >= len(f.msgs) {
		return nil, io.EOF
	}
	msg := f.msgs[f.pos]
	f.pos++
	return msg, nil
}

func (f *fakeULogSource) Header() parser.ULogHeader {
	return f.header
}

func decoded(name string, fields ...parser.FieldValue) *parser.DecodedMessage {
	return &parser.DecodedMessage{Name: name, Fields: fields}
}

func field(name string, value any) parser.FieldValue {
	return parser.FieldValue{Name: name, Value: value}
}

func TestCalculateULogMetrics(t *testing.T) {
	headerTime := time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)
	header := parser.ULogHeader{Timestamp: uint64(headerTime.UnixMicro())}

	source := &fakeULogSource{
		header: header,
		msgs: []*parser.DecodedMessage{
			decoded("vehicle_local_position",
				field("timestamp", uint64(1_000_000)),
				field("z", -10.0),
				field("vx", 3.0), field("vy", 4.0), field("vz", 0.0),
			),
			decoded("vehicle_local_position",
				field("timestamp", uint64(2_000_000)),
				field("z", -25.5),
				field("vx", 0.0), field("vy", 0.0), field("vz", 2.0),
			),
			decoded("vehicle_global_position",
				field("timestamp", uint64(1_500_000)),
				field("alt", 500.0),
			),
			decoded("battery_status",
				field("timestamp", uint64(1_500_000)),
				field("voltage_filtered", 12.6),
			),
			decoded("battery_status",
				field("timestamp", uint64(1_800_000)),
				field("voltage_filtered", 12.4),
			),
		},
	}

	got, err := CalculateULogMetrics(source)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	if got.Records != 5 {
		t.Errorf("Records = %d, хотели 5", got.Records)
	}
	if math.Abs(got.MaxAltitude-25.5) > 1e-9 {
		t.Errorf("MaxAltitude = %v, хотели 25.5 (локальная высота приоритетнее)", got.MaxAltitude)
	}
	if math.Abs(got.MaxSpeed-5) > 1e-9 {
		t.Errorf("MaxSpeed = %v, хотели 5", got.MaxSpeed)
	}
	if math.Abs(got.AvgSpeed-3.5) > 1e-9 {
		t.Errorf("AvgSpeed = %v, хотели 3.5", got.AvgSpeed)
	}
	if math.Abs(got.MinVoltage-12.4) > 1e-9 {
		t.Errorf("MinVoltage = %v, хотели 12.4", got.MinVoltage)
	}
	if got.Duration != time.Second {
		t.Errorf("Duration = %v, хотели 1s", got.Duration)
	}
	if !got.Start.Equal(headerTime) {
		t.Errorf("Start = %v, хотели %v", got.Start, headerTime)
	}
	if !got.End.Equal(headerTime.Add(time.Second)) {
		t.Errorf("End = %v, хотели %v", got.End, headerTime.Add(time.Second))
	}
}

func TestCalculateULogMetricsGlobalAndGPS(t *testing.T) {
	headerTime := time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)
	source := &fakeULogSource{
		header: parser.ULogHeader{Timestamp: uint64(headerTime.UnixMicro())},
		msgs: []*parser.DecodedMessage{
			decoded("vehicle_global_position",
				field("timestamp", uint64(100)),
				field("alt", 120.0),
			),
			decoded("vehicle_global_position",
				field("timestamp", uint64(200)),
				field("alt", 350.0),
			),
			decoded("sensor_gps",
				field("timestamp", uint64(150)),
				field("vel_m_s", 10.0),
			),
			decoded("sensor_gps",
				field("timestamp", uint64(250)),
				field("vel_m_s", 12.5),
			),
		},
	}

	got, err := CalculateULogMetrics(source)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	if math.Abs(got.MaxAltitude-350) > 1e-9 {
		t.Errorf("MaxAltitude = %v, хотели 350", got.MaxAltitude)
	}
	if math.Abs(got.MaxSpeed-12.5) > 1e-9 {
		t.Errorf("MaxSpeed = %v, хотели 12.5", got.MaxSpeed)
	}
	if math.Abs(got.AvgSpeed-11.25) > 1e-9 {
		t.Errorf("AvgSpeed = %v, хотели 11.25", got.AvgSpeed)
	}
	if got.MinVoltage != 0 {
		t.Errorf("MinVoltage = %v, хотели 0 (нет battery_status)", got.MinVoltage)
	}
	if got.Duration != 150*time.Microsecond {
		t.Errorf("Duration = %v, хотели 150µs", got.Duration)
	}
}

func TestCalculateULogMetricsSkipsNaNAndMissing(t *testing.T) {
	source := &fakeULogSource{
		header: parser.ULogHeader{Timestamp: 1_700_000_000_000_000},
		msgs: []*parser.DecodedMessage{
			decoded("vehicle_local_position",
				field("timestamp", uint64(10)),
				field("z", math.NaN()),
			),
			decoded("battery_status",
				field("timestamp", uint64(20)),
				field("voltage_filtered", math.Inf(1)),
			),
			decoded("unknown_topic", field("timestamp", uint64(30))),
		},
	}

	got, err := CalculateULogMetrics(source)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	if got.Records != 3 {
		t.Errorf("Records = %d, хотели 3", got.Records)
	}
	if got.MaxAltitude != 0 || got.MaxSpeed != 0 || got.MinVoltage != 0 {
		t.Errorf("ожидали нулевые метрики, получили %+v", got)
	}
	if got.Duration != 20*time.Microsecond {
		t.Errorf("Duration = %v, хотели 20µs", got.Duration)
	}
}

func TestCalculateULogMetricsEmpty(t *testing.T) {
	if _, err := CalculateULogMetrics(&fakeULogSource{}); !errors.Is(err, ErrNoRecords) {
		t.Fatalf("ошибка = %v, хотели ErrNoRecords", err)
	}
	if _, err := CalculateULogMetrics(nil); !errors.Is(err, ErrNoRecords) {
		t.Fatalf("ошибка = %v, хотели ErrNoRecords", err)
	}
}

func TestCalculateULogMetricsSourceError(t *testing.T) {
	source := &fakeULogSource{err: errors.New("диск отвалился")}
	if _, err := CalculateULogMetrics(source); err == nil {
		t.Fatal("ожидали ошибку источника")
	}
}

// TestCalculateULogMetricsWithoutHeaderTime проверяет, что при нулевом
// времени в заголовке длительность всё равно считается.
func TestCalculateULogMetricsWithoutHeaderTime(t *testing.T) {
	source := &fakeULogSource{
		msgs: []*parser.DecodedMessage{
			decoded("vehicle_local_position",
				field("timestamp", uint64(100)),
				field("z", -5.0),
			),
			decoded("vehicle_local_position",
				field("timestamp", uint64(600)),
				field("z", -5.0),
			),
		},
	}

	got, err := CalculateULogMetrics(source)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if got.Duration != 500*time.Microsecond {
		t.Errorf("Duration = %v, хотели 500µs", got.Duration)
	}
	if !got.Start.IsZero() {
		t.Errorf("Start = %v, хотели нулевое время", got.Start)
	}
}

// TestCalculateULogMetricsSamples проверяет точки графика высоты.
func TestCalculateULogMetricsSamples(t *testing.T) {
	source := &fakeULogSource{
		header: parser.ULogHeader{Timestamp: 1_700_000_000_000_000},
		msgs: []*parser.DecodedMessage{
			decoded("vehicle_local_position",
				field("timestamp", uint64(1_000_000)),
				field("z", -10.0),
			),
			decoded("vehicle_global_position",
				field("timestamp", uint64(2_000_000)),
				field("alt", 500.0),
			),
			decoded("vehicle_local_position",
				field("timestamp", uint64(3_000_000)),
				field("z", -20.0),
			),
		},
	}

	got, err := CalculateULogMetrics(source)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	// Локальная позиция приоритетнее, поэтому глобальная в график не попадает.
	if len(got.Samples) != 2 {
		t.Fatalf("точек %d, хотели 2: %+v", len(got.Samples), got.Samples)
	}
	if got.Samples[0].Offset != 0 || got.Samples[0].Altitude != 10 {
		t.Errorf("точка 0 = %+v", got.Samples[0])
	}
	if got.Samples[1].Offset != 2*time.Second || got.Samples[1].Altitude != 20 {
		t.Errorf("точка 1 = %+v", got.Samples[1])
	}
}
