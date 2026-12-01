package batch_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"logan/internal/batch"
	"logan/internal/metrics"
	"logan/internal/storage"
)

const (
	validCSV = `time,altitude,speed,voltage
2024-05-01T10:00:00Z,100,10,12.6
2024-05-01T10:00:30Z,150,20,12.2
`

	anotherCSV = `time,altitude,speed,voltage
2024-06-01T12:00:00Z,50,5,12.8
2024-06-01T12:01:00Z,70,7,12.4
`

	brokenCSV = `time,altitude,speed,voltage
2024-05-01T10:00:00Z,100,10,12.6
2024-05-01T10:00:01Z,abc,15,12.5
`
)

// writeFile создаёт файл вместе с родительскими папками.
func writeFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("создание папки: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("запись %s: %v", path, err)
	}
}

// saveSummary сохраняет сводку в тестовую БД.
func saveSummary(ctx context.Context, store *storage.Store, path string, summary metrics.Summary) error {
	flight := storage.Flight{
		FileName:    filepath.Base(path),
		Date:        summary.Start,
		Duration:    summary.Duration,
		MaxAltitude: summary.MaxAltitude,
		MaxSpeed:    summary.MaxSpeed,
		MinVoltage:  summary.MinVoltage,
		AvgSpeed:    summary.AvgSpeed,
	}

	descriptions := make([]string, 0, len(summary.Anomalies))
	for _, anomaly := range summary.Anomalies {
		descriptions = append(descriptions, anomaly.Description)
	}
	flight.Anomalies = strings.Join(descriptions, ", ")

	samples := make([]storage.Sample, 0, len(summary.Samples))
	for _, sample := range summary.Samples {
		samples = append(samples, storage.Sample{Offset: sample.Offset, Altitude: sample.Altitude})
	}

	_, err := store.SaveFlightWithSamples(ctx, flight, samples)
	return err
}

func TestRunProcessesFolder(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "good.csv"), validCSV)
	writeFile(t, filepath.Join(dir, "nested", "good2.csv"), anotherCSV)
	writeFile(t, filepath.Join(dir, "nested", "broken.csv"), brokenCSV)
	writeFile(t, filepath.Join(dir, "UPPER.CSV"), validCSV)
	writeFile(t, filepath.Join(dir, "notes.txt"), "не лог")

	report, err := batch.Run(context.Background(), batch.Options{Dir: dir, Workers: 2})
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	if report.Total != 4 {
		t.Errorf("Total = %d, хотели 4 (рекурсия и регистр расширения)", report.Total)
	}
	if report.Succeeded != 3 {
		t.Errorf("Succeeded = %d, хотели 3", report.Succeeded)
	}
	if report.Failed != 1 {
		t.Errorf("Failed = %d, хотели 1", report.Failed)
	}
	if report.Saved != 0 {
		t.Errorf("Saved = %d, хотели 0 (без Save)", report.Saved)
	}
	if len(report.Results) != 4 {
		t.Fatalf("Results = %d, хотели 4", len(report.Results))
	}

	for i := 1; i < len(report.Results); i++ {
		if report.Results[i-1].Path > report.Results[i].Path {
			t.Errorf("результаты не отсортированы по пути")
			break
		}
	}

	var broken *batch.Result
	for i := range report.Results {
		if strings.HasSuffix(report.Results[i].Path, "broken.csv") {
			broken = &report.Results[i]
		}
	}
	if broken == nil {
		t.Fatal("нет результата для broken.csv")
	}
	if broken.Err == nil {
		t.Error("для broken.csv ожидали ошибку")
	}
	if !strings.Contains(broken.Err.Error(), "altitude") {
		t.Errorf("ошибка не указывает на колонку: %v", broken.Err)
	}

	var good *batch.Result
	for i := range report.Results {
		if strings.HasSuffix(report.Results[i].Path, filepath.Join("nested", "good2.csv")) {
			good = &report.Results[i]
		}
	}
	if good == nil {
		t.Fatal("нет результата для nested/good2.csv")
	}
	if good.Summary.MaxAltitude != 70 {
		t.Errorf("MaxAltitude = %v, хотели 70", good.Summary.MaxAltitude)
	}
	if good.Summary.Records != 2 {
		t.Errorf("Records = %d, хотели 2", good.Summary.Records)
	}
	if len(good.Summary.Samples) != 2 {
		t.Errorf("точек %d, хотели 2", len(good.Summary.Samples))
	}
}

func TestRunSavesToDatabase(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "one.csv"), validCSV)
	writeFile(t, filepath.Join(dir, "sub", "two.csv"), anotherCSV)

	store, err := storage.Open(filepath.Join(t.TempDir(), "flights.db"))
	if err != nil {
		t.Fatalf("открытие БД: %v", err)
	}
	defer store.Close()

	report, err := batch.Run(context.Background(), batch.Options{
		Dir:     dir,
		Workers: 4,
		Save: func(ctx context.Context, path string, summary metrics.Summary) error {
			return saveSummary(ctx, store, path, summary)
		},
	})
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	if report.Succeeded != 2 || report.Saved != 2 {
		t.Fatalf("Succeeded = %d, Saved = %d; хотели 2 и 2", report.Succeeded, report.Saved)
	}

	flights, err := store.ListFlights(context.Background())
	if err != nil {
		t.Fatalf("список полётов: %v", err)
	}
	if len(flights) != 2 {
		t.Fatalf("в БД %d полётов, хотели 2", len(flights))
	}

	for _, flight := range flights {
		samples, err := store.ListFlightSamples(context.Background(), flight.ID)
		if err != nil {
			t.Fatalf("точки полёта %d: %v", flight.ID, err)
		}
		if len(samples) != 2 {
			t.Errorf("у полёта %d %d точек, хотели 2", flight.ID, len(samples))
		}
	}
}

func TestRunEmptyFolder(t *testing.T) {
	report, err := batch.Run(context.Background(), batch.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if report.Total != 0 || report.Succeeded != 0 || report.Failed != 0 {
		t.Errorf("для пустой папки получили %+v", report)
	}
}

func TestRunMissingFolder(t *testing.T) {
	if _, err := batch.Run(context.Background(), batch.Options{
		Dir: filepath.Join(t.TempDir(), "nope"),
	}); err == nil {
		t.Fatal("ожидали ошибку для отсутствующей папки")
	}
}

func TestRunCanceledContext(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "one.csv"), validCSV)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	report, err := batch.Run(ctx, batch.Options{Dir: dir, Workers: 2})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ошибка = %v, хотели context.Canceled", err)
	}
	if report.Total != 1 {
		t.Errorf("Total = %d, хотели 1", report.Total)
	}
}

func TestSummarizeFileULogAndCSV(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "flight.csv"), validCSV)

	csvSummary, err := batch.SummarizeFile(filepath.Join(dir, "flight.csv"))
	if err != nil {
		t.Fatalf("CSV: %v", err)
	}
	if csvSummary.Summary.MaxAltitude != 150 {
		t.Errorf("CSV MaxAltitude = %v, хотели 150", csvSummary.Summary.MaxAltitude)
	}
	if len(csvSummary.Summary.Samples) != 2 {
		t.Errorf("CSV точек %d, хотели 2", len(csvSummary.Summary.Samples))
	}

	ulogPath := filepath.Join(dir, "flight.ulg")
	if err := os.WriteFile(ulogPath, buildULog(t), 0o600); err != nil {
		t.Fatalf("запись ULog: %v", err)
	}
	ulogSummary, err := batch.SummarizeFile(ulogPath)
	if err != nil {
		t.Fatalf("ULog: %v", err)
	}
	if ulogSummary.Summary.MaxAltitude != 20 {
		t.Errorf("ULog MaxAltitude = %v, хотели 20", ulogSummary.Summary.MaxAltitude)
	}
	if len(ulogSummary.Summary.Samples) != 3 {
		t.Errorf("ULog точек %d, хотели 3", len(ulogSummary.Summary.Samples))
	}
}

// --- сборка минимального ULog-файла для тестов ---

func testU16(v uint16) []byte {
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, v)
	return b
}

func testU64(v uint64) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, v)
	return b
}

func testF32(v float32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, math.Float32bits(v))
	return b
}

func addULogMessage(buf *bytes.Buffer, typ byte, payload []byte) {
	buf.Write(testU16(uint16(len(payload))))
	buf.WriteByte(typ)
	buf.Write(payload)
}

// dataMessage собирает полезную нагрузку 'D': msg_id и данные.
func dataMessage(id uint16, parts ...[]byte) []byte {
	payload := testU16(id)
	for _, part := range parts {
		payload = append(payload, part...)
	}
	return payload
}

// subscriptionMessage собирает полезную нагрузку 'A': multi_id, msg_id, имя.
func subscriptionMessage(id uint16, name string) []byte {
	payload := append([]byte{0x00}, testU16(id)...)
	return append(payload, []byte(name)...)
}

// buildULog собирает лог с battery_status и vehicle_local_position.
func buildULog(t *testing.T) []byte {
	t.Helper()

	var buf bytes.Buffer
	buf.Write([]byte{'U', 'L', 'o', 'g', 0x01, 0x12, 0x35})
	buf.WriteByte(1)
	buf.Write(testU64(1_700_000_000_000_000))

	addULogMessage(&buf, 'F', []byte("battery_status:uint64_t timestamp;float voltage_filtered;"))
	addULogMessage(&buf, 'F', []byte("vehicle_local_position:uint64_t timestamp;float z;"))

	addULogMessage(&buf, 'A', subscriptionMessage(1, "battery_status"))
	addULogMessage(&buf, 'A', subscriptionMessage(2, "vehicle_local_position"))

	addULogMessage(&buf, 'D', dataMessage(1, testU64(1_000_000), testF32(12.5)))
	addULogMessage(&buf, 'D', dataMessage(2, testU64(1_000_000), testF32(-10)))
	addULogMessage(&buf, 'D', dataMessage(2, testU64(2_000_000), testF32(-20)))
	addULogMessage(&buf, 'D', dataMessage(2, testU64(3_000_000), testF32(-5)))

	return buf.Bytes()
}
