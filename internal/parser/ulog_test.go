package parser

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"time"
)

// makeHeader собирает 16-байтный заголовок ULog.
func makeHeader(version uint8, timestamp uint64) []byte {
	buf := make([]byte, 0, ulogHeaderSize)
	buf = append(buf, ulogMagic[:]...)
	buf = append(buf, version)
	var ts [8]byte
	binary.LittleEndian.PutUint64(ts[:], timestamp)
	buf = append(buf, ts[:]...)
	return buf
}

// makeMessage собирает сообщение: заголовок (размер + тип) и полезную нагрузку.
func makeMessage(typ ULogMessageType, payload []byte) []byte {
	buf := make([]byte, 0, ulogMessageHeaderSize+len(payload))
	var size [2]byte
	binary.LittleEndian.PutUint16(size[:], uint16(len(payload)))
	buf = append(buf, size[:]...)
	buf = append(buf, byte(typ))
	buf = append(buf, payload...)
	return buf
}

func TestReadULogHeader(t *testing.T) {
	wantTS := uint64(1_700_000_000_000_000)
	raw := makeHeader(1, wantTS)

	header, err := ReadULogHeader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	if header.Version != 1 {
		t.Errorf("Version = %d, хотели 1", header.Version)
	}
	if header.Timestamp != wantTS {
		t.Errorf("Timestamp = %d, хотели %d", header.Timestamp, wantTS)
	}
	if !bytes.Equal(header.Magic[:], ulogMagic[:]) {
		t.Errorf("Magic = % x, хотели % x", header.Magic, ulogMagic)
	}

	wantTime := time.UnixMicro(int64(wantTS)).UTC()
	if !header.Time().Equal(wantTime) {
		t.Errorf("Time() = %v, хотели %v", header.Time(), wantTime)
	}
}

func TestReadULogHeaderBadMagic(t *testing.T) {
	raw := makeHeader(1, 42)
	raw[0] = 'X' // портим сигнатуру

	_, err := ReadULogHeader(bytes.NewReader(raw))
	if !errors.Is(err, ErrInvalidULog) {
		t.Fatalf("ошибка = %v, хотели ErrInvalidULog", err)
	}
}

func TestReadULogHeaderTruncated(t *testing.T) {
	raw := makeHeader(1, 42)

	_, err := ReadULogHeader(bytes.NewReader(raw[:10]))
	if err == nil {
		t.Fatal("ожидали ошибку для обрезанного заголовка")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("ошибка = %v, хотели обёрнутый io.ErrUnexpectedEOF", err)
	}
}

func TestULogReaderMessages(t *testing.T) {
	flagBits := make([]byte, 40) // compat/incompat flags и appended offsets
	format := []byte("vehicle_attitude:uint64_t timestamp;float[4] q;")
	data := []byte{0x00, 0x00, 0xDE, 0xAD, 0xBE, 0xEF} // msg_id + данные

	var buf bytes.Buffer
	buf.Write(makeHeader(1, 1_700_000_000_000_000))
	buf.Write(makeMessage(MsgFlagBits, flagBits))
	buf.Write(makeMessage(MsgFormat, format))
	buf.Write(makeMessage(MsgData, data))

	reader, err := NewULogReader(&buf)
	if err != nil {
		t.Fatalf("не удалось открыть ридер: %v", err)
	}
	if reader.Header().Version != 1 {
		t.Errorf("Version = %d, хотели 1", reader.Header().Version)
	}

	want := []struct {
		typ  ULogMessageType
		size uint16
	}{
		{MsgFlagBits, 40},
		{MsgFormat, uint16(len(format))},
		{MsgData, uint16(len(data))},
	}

	for i, w := range want {
		msg, err := reader.NextMessage()
		if err != nil {
			t.Fatalf("сообщение %d: %v", i, err)
		}
		if msg.Type != w.typ {
			t.Errorf("сообщение %d: тип = %q, хотели %q", i, byte(msg.Type), byte(w.typ))
		}
		if msg.Size != w.size {
			t.Errorf("сообщение %d: Size = %d, хотели %d", i, msg.Size, w.size)
		}
		if uint16(len(msg.Data)) != w.size {
			t.Errorf("сообщение %d: длина данных = %d, хотели %d", i, len(msg.Data), w.size)
		}
	}

	if _, err := reader.NextMessage(); !errors.Is(err, io.EOF) {
		t.Fatalf("после конца файла ждали io.EOF, получили %v", err)
	}
}

func TestULogReaderTruncatedMessage(t *testing.T) {
	var buf bytes.Buffer
	buf.Write(makeHeader(1, 1))
	// Заголовок сообщения обещает 10 байт, а в файле только 3.
	var size [2]byte
	binary.LittleEndian.PutUint16(size[:], 10)
	buf.Write(size[:])
	buf.WriteByte(byte(MsgFormat))
	buf.Write([]byte("abc"))

	reader, err := NewULogReader(&buf)
	if err != nil {
		t.Fatalf("не удалось открыть ридер: %v", err)
	}

	_, err = reader.NextMessage()
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("ошибка = %v, хотели обёрнутый io.ErrUnexpectedEOF", err)
	}
}

func TestULogParserParse(t *testing.T) {
	t.Run("валидный заголовок", func(t *testing.T) {
		raw := makeHeader(1, 1_700_000_000_000_000)
		records, err := NewULogParser().Parse(bytes.NewReader(raw))

		if !errors.Is(err, ErrULogNotImplemented) {
			t.Fatalf("ошибка = %v, хотели ErrULogNotImplemented", err)
		}
		if records != nil {
			t.Errorf("ожидали nil вместо записей, получили %+v", records)
		}
	})

	t.Run("битая магия", func(t *testing.T) {
		raw := makeHeader(1, 1)
		raw[0] = 'X'

		if _, err := NewULogParser().Parse(bytes.NewReader(raw)); !errors.Is(err, ErrInvalidULog) {
			t.Fatalf("ошибка = %v, хотели ErrInvalidULog", err)
		}
	})
}

func TestULogMessageTypeString(t *testing.T) {
	tests := []struct {
		typ  ULogMessageType
		want string
	}{
		{MsgFlagBits, "Flag Bits"},
		{MsgFormat, "Format"},
		{MsgData, "Logged Data"},
		{MsgDropout, "Dropout"},
		{ULogMessageType('Z'), "Unknown('Z')"},
	}

	for _, tc := range tests {
		if got := tc.typ.String(); got != tc.want {
			t.Errorf("String(%q) = %q, хотели %q", byte(tc.typ), got, tc.want)
		}
	}
}
