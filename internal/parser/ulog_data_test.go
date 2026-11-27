package parser

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestULogDataNext(t *testing.T) {
	var buf bytes.Buffer
	buf.Write(makeHeader(1, 1_700_000_000_000_000))
	buf.Write(makeMessage(MsgFormat, []byte("battery_status:uint64_t timestamp;float voltage_filtered;")))
	buf.Write(makeMessage(MsgAddLogged, cat([]byte{0x00}, le16(1), []byte("battery_status"))))
	buf.Write(makeMessage(MsgData, cat(le16(1), le64(1000), lef32(12.5))))
	buf.Write(makeMessage(ULogMessageType('X'), []byte("unknown")))
	buf.Write(makeMessage(MsgData, cat(le16(1), le64(2000), lef32(12.4))))

	data, err := NewULogData(&buf)
	if err != nil {
		t.Fatalf("не удалось открыть данные: %v", err)
	}
	if data.Header().Version != 1 {
		t.Errorf("Version = %d, хотели 1", data.Header().Version)
	}

	first, err := data.Next()
	if err != nil {
		t.Fatalf("первое сообщение: %v", err)
	}
	if first.Name != "battery_status" || first.MsgID != 1 {
		t.Errorf("первое сообщение = %+v", first)
	}
	if v, _ := first.Field("voltage_filtered"); v.Value != float64(float32(12.5)) {
		t.Errorf("voltage = %v, хотели 12.5", v.Value)
	}

	second, err := data.Next()
	if err != nil {
		t.Fatalf("второе сообщение: %v", err)
	}
	if ts, _ := second.Field("timestamp"); ts.Value != uint64(2000) {
		t.Errorf("timestamp = %v, хотели 2000", ts.Value)
	}

	if _, err := data.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("после конца ждали io.EOF, получили %v", err)
	}

	if data.Total() != 5 {
		t.Errorf("Total = %d, хотели 5", data.Total())
	}
	counts := data.Counts()
	if counts[MsgFormat] != 1 || counts[MsgAddLogged] != 1 || counts[MsgData] != 2 {
		t.Errorf("Counts = %v", counts)
	}
	if counts[ULogMessageType('X')] != 1 {
		t.Errorf("неизвестный тип не посчитан: %v", counts)
	}
	if data.Problems() != 0 {
		t.Errorf("Problems = %d, хотели 0", data.Problems())
	}
	if data.Truncated() {
		t.Error("Truncated = true, хотели false")
	}
}

func TestULogDataSkipsBrokenMessages(t *testing.T) {
	var buf bytes.Buffer
	buf.Write(makeHeader(1, 1))
	buf.Write(makeMessage(MsgFormat, []byte("battery_status:uint64_t timestamp;float voltage_filtered;")))
	buf.Write(makeMessage(MsgAddLogged, cat([]byte{0x00}, le16(1), []byte("battery_status"))))
	// Битая D: заявлен формат на 12 байт, данных всего 3.
	buf.Write(makeMessage(MsgData, cat(le16(1), []byte{0x01, 0x02, 0x03})))
	// Корректная D после неё.
	buf.Write(makeMessage(MsgData, cat(le16(1), le64(100), lef32(12.2))))

	data, err := NewULogData(&buf)
	if err != nil {
		t.Fatalf("не удалось открыть данные: %v", err)
	}

	msg, err := data.Next()
	if err != nil {
		t.Fatalf("ожидали корректное сообщение после битого: %v", err)
	}
	if ts, _ := msg.Field("timestamp"); ts.Value != uint64(100) {
		t.Errorf("timestamp = %v", ts.Value)
	}
	if data.Problems() != 1 {
		t.Errorf("Problems = %d, хотели 1", data.Problems())
	}

	if _, err := data.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("ждали io.EOF, получили %v", err)
	}
}

func TestULogDataTruncated(t *testing.T) {
	var buf bytes.Buffer
	buf.Write(makeHeader(1, 1))
	buf.Write(makeMessage(MsgFormat, []byte("topic:uint8_t a;")))
	buf.Write(makeMessage(MsgAddLogged, cat([]byte{0x00}, le16(1), []byte("topic"))))
	buf.Write(makeMessage(MsgData, cat(le16(1), []byte{0x2A})))
	// Обрыв: два байта от следующего заголовка сообщения.
	buf.Write([]byte{0x05, 0x00})

	data, err := NewULogData(&buf)
	if err != nil {
		t.Fatalf("не удалось открыть данные: %v", err)
	}

	if _, err := data.Next(); err != nil {
		t.Fatalf("первое сообщение: %v", err)
	}
	if _, err := data.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("на обрыве ждали io.EOF, получили %v", err)
	}
	if !data.Truncated() {
		t.Error("Truncated = false, хотели true")
	}
}
