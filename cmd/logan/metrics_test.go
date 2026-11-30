package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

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

func TestDetectULog(t *testing.T) {
	dir := t.TempDir()

	ulogPath := filepath.Join(dir, "flight.ulg")
	if err := os.WriteFile(ulogPath, buildTestULog(t), 0o600); err != nil {
		t.Fatalf("запись ULog: %v", err)
	}

	csvPath := filepath.Join(dir, "flight.csv")
	csv := "time,altitude,speed,voltage\n2024-05-01T10:00:00Z,10,5,12.6\n"
	if err := os.WriteFile(csvPath, []byte(csv), 0o600); err != nil {
		t.Fatalf("запись CSV: %v", err)
	}

	if ok, err := detectULog(ulogPath); err != nil || !ok {
		t.Errorf("detectULog(ulog) = %v, %v; хотели true, nil", ok, err)
	}
	if ok, err := detectULog(csvPath); err != nil || ok {
		t.Errorf("detectULog(csv) = %v, %v; хотели false, nil", ok, err)
	}
	if _, err := detectULog(filepath.Join(dir, "missing.bin")); err == nil {
		t.Error("ожидали ошибку для отсутствующего файла")
	}
}

func TestCalculateSummaryULog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flight.ulg")
	if err := os.WriteFile(path, buildTestULog(t), 0o600); err != nil {
		t.Fatalf("запись ULog: %v", err)
	}

	summary, notes, err := calculateSummary(path)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if len(notes) != 0 {
		t.Errorf("notes = %v, хотели пусто", notes)
	}

	if summary.Records != 4 {
		t.Errorf("Records = %d, хотели 4", summary.Records)
	}
	if math.Abs(summary.MaxAltitude-20) > 1e-6 {
		t.Errorf("MaxAltitude = %v, хотели 20", summary.MaxAltitude)
	}
	if math.Abs(summary.MaxSpeed-5) > 1e-6 {
		t.Errorf("MaxSpeed = %v, хотели 5", summary.MaxSpeed)
	}
	if math.Abs(summary.AvgSpeed-3) > 1e-6 {
		t.Errorf("AvgSpeed = %v, хотели 3", summary.AvgSpeed)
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
	if len(summary.Samples) != 2 {
		t.Errorf("точек графика %d, хотели 2", len(summary.Samples))
	}
}

func TestCalculateSummaryCSV(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flight.csv")
	csv := "time,altitude,speed,voltage\n" +
		"2024-05-01T10:00:00Z,100,10,12.6\n" +
		"2024-05-01T10:00:30Z,150,20,12.2\n"
	if err := os.WriteFile(path, []byte(csv), 0o600); err != nil {
		t.Fatalf("запись CSV: %v", err)
	}

	summary, _, err := calculateSummary(path)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	if summary.Records != 2 {
		t.Errorf("Records = %d, хотели 2", summary.Records)
	}
	if math.Abs(summary.MaxAltitude-150) > 1e-6 {
		t.Errorf("MaxAltitude = %v, хотели 150", summary.MaxAltitude)
	}
	if summary.Duration != 30*time.Second {
		t.Errorf("Duration = %v, хотели 30s", summary.Duration)
	}
}
