package parser

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

// ULog — бинарный формат логов PX4.
// Спецификация: https://docs.px4.io/main/en/dev_log/ulog_file_format.html
const (
	// ulogHeaderSize — размер заголовка файла: магия (7) + версия (1) + время (8).
	ulogHeaderSize = 16
	// ulogMessageHeaderSize — размер заголовка сообщения: размер (2) + тип (1).
	ulogMessageHeaderSize = 3
)

// ulogMagic — сигнатура файла: "ULog" и байты 0x01 0x12 0x35.
var ulogMagic = [7]byte{'U', 'L', 'o', 'g', 0x01, 0x12, 0x35}

// Ошибки разбора ULog.
var (
	// ErrInvalidULog — файл не начинается с сигнатуры ULog.
	ErrInvalidULog = errors.New("файл не является ULog")
	// ErrULogNotImplemented — скелет прочитал заголовок, но разбор
	// содержимого сообщений ещё не реализован.
	ErrULogNotImplemented = errors.New("разбор содержимого ULog пока не реализован")
)

// ULogHeader — заголовок файла ULog.
type ULogHeader struct {
	// Magic — сигнатура файла (всегда ulogMagic для валидного лога).
	Magic [7]byte
	// Version — версия формата (сейчас 1).
	Version uint8
	// Timestamp — время начала логирования в микросекундах.
	Timestamp uint64
}

// Time возвращает время начала логирования в UTC.
func (h ULogHeader) Time() time.Time {
	return time.UnixMicro(int64(h.Timestamp)).UTC()
}

// ULogMessageType — тип сообщения ULog (однобайтовый код).
type ULogMessageType byte

// Типы сообщений ULog.
const (
	MsgFlagBits           ULogMessageType = 'B' // Flag Bits
	MsgFormat             ULogMessageType = 'F' // Format
	MsgInfo               ULogMessageType = 'I' // Information
	MsgMultiInfo          ULogMessageType = 'M' // Multi Information
	MsgParameter          ULogMessageType = 'P' // Parameter
	MsgDefaultParameter   ULogMessageType = 'Q' // Default Parameter
	MsgAddLogged          ULogMessageType = 'A' // Subscription
	MsgRemoveLogged       ULogMessageType = 'R' // Unsubscription
	MsgData               ULogMessageType = 'D' // Logged Data
	MsgLoggedString       ULogMessageType = 'L' // Logged String
	MsgTaggedLoggedString ULogMessageType = 'C' // Tagged Logged String
	MsgSync               ULogMessageType = 'S' // Synchronization
	MsgDropout            ULogMessageType = 'O' // Dropout
)

// String возвращает человекочитаемое имя типа сообщения.
func (t ULogMessageType) String() string {
	switch t {
	case MsgFlagBits:
		return "Flag Bits"
	case MsgFormat:
		return "Format"
	case MsgInfo:
		return "Info"
	case MsgMultiInfo:
		return "Multi Info"
	case MsgParameter:
		return "Parameter"
	case MsgDefaultParameter:
		return "Default Parameter"
	case MsgAddLogged:
		return "Subscription"
	case MsgRemoveLogged:
		return "Unsubscription"
	case MsgData:
		return "Logged Data"
	case MsgLoggedString:
		return "Logged String"
	case MsgTaggedLoggedString:
		return "Tagged String"
	case MsgSync:
		return "Sync"
	case MsgDropout:
		return "Dropout"
	default:
		return fmt.Sprintf("Unknown(%q)", byte(t))
	}
}

// ULogMessage — сообщение ULog вместе с полезной нагрузкой.
type ULogMessage struct {
	// Type — тип сообщения.
	Type ULogMessageType
	// Size — размер полезной нагрузки в байтах (без заголовка).
	Size uint16
	// Data — полезная нагрузка.
	Data []byte
}

// DetectULog читает начало потока и сообщает, начинается ли он
// с сигнатуры ULog. Короткие файлы просто считаются не-ULog.
func DetectULog(r io.Reader) (bool, error) {
	var magic [len(ulogMagic)]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return false, nil
		}
		return false, fmt.Errorf("чтение начала файла: %w", err)
	}
	return bytes.Equal(magic[:], ulogMagic[:]), nil
}

// ReadULogHeader читает 16-байтный заголовок и проверяет магию.
func ReadULogHeader(r io.Reader) (ULogHeader, error) {
	var raw [ulogHeaderSize]byte
	if _, err := io.ReadFull(r, raw[:]); err != nil {
		return ULogHeader{}, fmt.Errorf("чтение заголовка ULog: %w", err)
	}

	var h ULogHeader
	copy(h.Magic[:], raw[:len(ulogMagic)])
	if !bytes.Equal(h.Magic[:], ulogMagic[:]) {
		return ULogHeader{}, fmt.Errorf("%w: ожидали % x, получили % x",
			ErrInvalidULog, ulogMagic, h.Magic)
	}
	h.Version = raw[7]
	h.Timestamp = binary.LittleEndian.Uint64(raw[8:ulogHeaderSize])

	return h, nil
}

// ULogReader последовательно читает сообщения ULog.
type ULogReader struct {
	r      io.Reader
	header ULogHeader
}

// NewULogReader читает заголовок и возвращает читатель сообщений.
func NewULogReader(r io.Reader) (*ULogReader, error) {
	header, err := ReadULogHeader(r)
	if err != nil {
		return nil, err
	}
	return &ULogReader{r: r, header: header}, nil
}

// Header возвращает заголовок файла.
func (u *ULogReader) Header() ULogHeader {
	return u.header
}

// NextMessage читает следующее сообщение. По достижении конца файла
// возвращает io.EOF. Если файл обрывается на середине сообщения,
// возвращает ошибку, обёрнутую вокруг io.ErrUnexpectedEOF.
func (u *ULogReader) NextMessage() (ULogMessage, error) {
	var head [ulogMessageHeaderSize]byte
	if _, err := io.ReadFull(u.r, head[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return ULogMessage{}, io.EOF
		}
		return ULogMessage{}, fmt.Errorf("чтение заголовка сообщения: %w", err)
	}

	msg := ULogMessage{
		Type: ULogMessageType(head[2]),
		Size: binary.LittleEndian.Uint16(head[0:2]),
	}
	if msg.Size > 0 {
		msg.Data = make([]byte, msg.Size)
		if _, err := io.ReadFull(u.r, msg.Data); err != nil {
			return ULogMessage{}, fmt.Errorf("чтение сообщения %q (%d байт): %w",
				byte(msg.Type), msg.Size, err)
		}
	}

	return msg, nil
}

// ULogParser — скелет парсера ULog, реализующий Parser.
// Сейчас он только проверяет заголовок файла; сопоставление сообщений
// с полями Record появится в следующих итерациях.
type ULogParser struct{}

// NewULogParser создаёт скелет парсера ULog.
func NewULogParser() *ULogParser {
	return &ULogParser{}
}

// Parse читает заголовок и сообщает, что полный разбор ещё не готов.
func (p *ULogParser) Parse(r io.Reader) ([]Record, error) {
	reader, err := NewULogReader(r)
	if err != nil {
		return nil, err
	}

	return nil, fmt.Errorf("%w (заголовок: версия %d, старт %s)",
		ErrULogNotImplemented,
		reader.header.Version,
		reader.header.Time().Format(time.RFC3339),
	)
}
