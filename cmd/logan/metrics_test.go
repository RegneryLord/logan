package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"logan/internal/batch"
	"logan/internal/storage"
)

const testCSV = `time,altitude,speed,voltage
2024-05-01T10:00:00Z,100,10,12.6
2024-05-01T10:00:30Z,150,20,12.2
`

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

func testCat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// addTestMessage дописывает сообщение ULog: размер, тип, полезная нагрузка.
func addTestMessage(buf *bytes.Buffer, typ byte, payload []byte) {
	buf.Write(testU16(uint16(len(payload))))
	buf.WriteByte(typ)
	buf.Write(payload)
}

// buildTestULog собирает минимальный ULog-лог с двумя топиками.
func buildTestULog(t *testing.T) []byte {
	t.Helper()

	headerTime := time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)

	var buf bytes.Buffer
	buf.Write([]byte{'U', 'L', 'o', 'g', 0x01, 0x12, 0x35})
	buf.WriteByte(1)
	buf.Write(testU64(uint64(headerTime.UnixMicro())))

	addTestMessage(&buf, 'F', []byte("battery_status:uint64_t timestamp;float voltage_filtered;"))
	addTestMessage(&buf, 'F', []byte("vehicle_local_position:uint64_t timestamp;float z;float vx;float vy;float vz;"))
	addTestMessage(&buf, 'A', testCat([]byte{0x00}, testU16(7), []byte("battery_status")))
	addTestMessage(&buf, 'A', testCat([]byte{0x00}, testU16(9), []byte("vehicle_local_position")))

	addTestMessage(&buf, 'D', testCat(testU16(7), testU64(1_500_000), testF32(12.3)))
	addTestMessage(&buf, 'D', testCat(
		testU16(9), testU64(1_000_000),
		testF32(-12), testF32(3), testF32(4), testF32(0),
	))
	addTestMessage(&buf, 'D', testCat(testU16(7), testU64(1_700_000), testF32(12.1)))
	addTestMessage(&buf, 'D', testCat(
		testU16(9), testU64(2_000_000),
		testF32(-20), testF32(0), testF32(0), testF32(1),
	))

	return buf.Bytes()
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("создание папки: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("запись %s: %v", path, err)
	}
}

func TestSummarizeULogFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flight.ulg")
	if err := os.WriteFile(path, buildTestULog(t), 0o600); err != nil {
		t.Fatalf("запись ULog: %v", err)
	}

	fileSummary, err := batch.SummarizeFile(path)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	summary := fileSummary.Summary

	if summary.Records != 4 {
		t.Errorf("Records = %d, хотели 4", summary.Records)
	}
	if math.Abs(summary.MaxAltitude-20) > 1e-6 {
		t.Errorf("MaxAltitude = %v, хотели 20", summary.MaxAltitude)
	}
	if math.Abs(summary.MaxSpeed-5) > 1e-6 {
		t.Errorf("MaxSpeed = %v, хотели 5", summary.MaxSpeed)
	}
	if math.Abs(summary.MinVoltage-12.1) > 1e-6 {
		t.Errorf("MinVoltage = %v, хотели 12.1", summary.MinVoltage)
	}
	if summary.Duration != time.Second {
		t.Errorf("Duration = %v, хотели 1s", summary.Duration)
	}

	wantStart := time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)
	if !summary.Start.Equal(wantStart) {
		t.Errorf("Start = %v, хотели %v", summary.Start, wantStart)
	}
}

func TestSummarizeCSVFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flight.csv")
	writeTestFile(t, path, testCSV)

	fileSummary, err := batch.SummarizeFile(path)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if fileSummary.Summary.Records != 2 {
		t.Errorf("Records = %d, хотели 2", fileSummary.Summary.Records)
	}
	if fileSummary.Summary.MaxAltitude != 150 {
		t.Errorf("MaxAltitude = %v, хотели 150", fileSummary.Summary.MaxAltitude)
	}
	if fileSummary.Summary.Duration != 30*time.Second {
		t.Errorf("Duration = %v, хотели 30s", fileSummary.Summary.Duration)
	}
}

func TestRunBatchMetricsCommand(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "good.csv"), testCSV)
	writeTestFile(t, filepath.Join(dir, "nested", "good2.csv"), testCSV)
	writeTestFile(t, filepath.Join(dir, "broken.csv"), "time,altitude,speed,voltage\n2024-05-01T10:00:00Z,oops,1,12\n")

	cmd := &cobra.Command{}
	var buf bytes.Buffer
	cmd.SetOut(&buf)

	if err := runBatchMetrics(cmd, dir, false, ""); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	output := buf.String()
	for _, want := range []string{
		"Пакетная обработка:",
		"найдено файлов: 3",
		"[ok]",
		"[err]",
		"Успешно: 2",
		"С ошибками: 1",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("в выводе нет %q:\n%s", want, output)
		}
	}
}

func TestRunBatchMetricsCommandSaves(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "good.csv"), testCSV)

	dbPath := filepath.Join(t.TempDir(), "flights.db")
	cmd := &cobra.Command{}
	var buf bytes.Buffer
	cmd.SetOut(&buf)

	if err := runBatchMetrics(cmd, dir, true, dbPath); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	if output := buf.String(); !strings.Contains(output, "Сохранено в БД: 1") {
		t.Errorf("в выводе нет строки о сохранении:\n%s", output)
	}

	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatalf("открытие БД: %v", err)
	}
	defer store.Close()

	flights, err := store.ListFlights(context.Background())
	if err != nil {
		t.Fatalf("список полётов: %v", err)
	}
	if len(flights) != 1 {
		t.Fatalf("в БД %d полётов, хотели 1", len(flights))
	}
	if flights[0].FileName != "good.csv" {
		t.Errorf("FileName = %q", flights[0].FileName)
	}
}

func TestMetricsShowsDashWithoutBattery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nobat.ulg")
	if err := os.WriteFile(path, buildTestULogNoBattery(t), 0o600); err != nil {
		t.Fatalf("запись ULog: %v", err)
	}

	cmd := &cobra.Command{}
	var buf bytes.Buffer
	cmd.SetOut(&buf)

	if err := runMetrics(cmd, path, false, ""); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "Минимальное напряжение") || !strings.Contains(out, "—") {
		t.Errorf("нет прочерка вместо напряжения:\n%s", out)
	}
	if strings.Contains(out, "0.00 В") {
		t.Errorf("напряжение показано как 0.00 В:\n%s", out)
	}
}

// buildTestULogNoBattery собирает лог без топика battery_status.
func buildTestULogNoBattery(t *testing.T) []byte {
	t.Helper()

	var buf bytes.Buffer
	buf.Write([]byte{'U', 'L', 'o', 'g', 0x01, 0x12, 0x35})
	buf.WriteByte(1)
	buf.Write(testU64(uint64(time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC).UnixMicro())))

	addTestMessage(&buf, 'F', []byte("vehicle_local_position:uint64_t timestamp;float z;"))
	addTestMessage(&buf, 'A', testCat([]byte{0x00}, testU16(9), []byte("vehicle_local_position")))
	addTestMessage(&buf, 'D', testCat(testU16(9), testU64(1_000_000), testF32(-10)))

	return buf.Bytes()
}

const lowVoltageCSV = `time,altitude,speed,voltage
2024-05-01T10:00:00Z,10,5,9.8
2024-05-01T10:00:01Z,11,6,9.9
`

func TestMetricsCommandPrintsAnomalies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "low.csv")
	writeTestFile(t, path, lowVoltageCSV)

	cmd := &cobra.Command{}
	var buf bytes.Buffer
	cmd.SetOut(&buf)

	if err := runMetrics(cmd, path, false, ""); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	out := buf.String()
	for _, want := range []string{"Найдены аномалии", "Просадка напряжения", "\x1b[31m"} {
		if !strings.Contains(out, want) {
			t.Errorf("в выводе нет %q:\n%s", want, out)
		}
	}
}

func TestMetricsSaveAnomalies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "low.csv")
	writeTestFile(t, path, lowVoltageCSV)

	dbPath := filepath.Join(t.TempDir(), "flights.db")
	cmd := &cobra.Command{}
	var buf bytes.Buffer
	cmd.SetOut(&buf)

	if err := runMetrics(cmd, path, true, dbPath); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatalf("открытие БД: %v", err)
	}
	defer store.Close()

	flights, err := store.ListFlights(context.Background())
	if err != nil {
		t.Fatalf("список полётов: %v", err)
	}
	if len(flights) != 1 {
		t.Fatalf("в БД %d полётов, хотели 1", len(flights))
	}
	if !strings.Contains(flights[0].Anomalies, "Просадка напряжения") {
		t.Errorf("Anomalies = %q", flights[0].Anomalies)
	}
}
