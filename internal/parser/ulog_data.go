package parser

import (
	"encoding/binary"
	"errors"
	"io"
)

// ULogData читает ULog-файл и отдаёт декодированные 'D'-сообщения.
// Форматы ('F') и подписки ('A') обрабатываются внутри, служебные
// сообщения пропускаются.
type ULogData struct {
	reader  *ULogReader
	decoder *Decoder

	counts    map[ULogMessageType]int
	total     int
	problems  int
	truncated bool
}

// NewULogData читает заголовок и готовится к чтению данных.
func NewULogData(r io.Reader) (*ULogData, error) {
	reader, err := NewULogReader(r)
	if err != nil {
		return nil, err
	}

	return &ULogData{
		reader:  reader,
		decoder: NewDecoder(),
		counts:  make(map[ULogMessageType]int),
	}, nil
}

// Header возвращает заголовок файла.
func (d *ULogData) Header() ULogHeader {
	return d.reader.Header()
}

// Counts возвращает копию счётчиков сообщений по типам.
func (d *ULogData) Counts() map[ULogMessageType]int {
	counts := make(map[ULogMessageType]int, len(d.counts))
	for typ, n := range d.counts {
		counts[typ] = n
	}
	return counts
}

// Total возвращает число прочитанных сообщений всех типов.
func (d *ULogData) Total() int {
	return d.total
}

// Problems возвращает число сообщений, которые не удалось разобрать.
func (d *ULogData) Problems() int {
	return d.problems
}

// Truncated сообщает, обрывается ли файл на середине сообщения.
func (d *ULogData) Truncated() bool {
	return d.truncated
}

// Next возвращает следующее декодированное сообщение или io.EOF.
// Некорректные сообщения пропускаются и учитываются в Problems.
func (d *ULogData) Next() (*DecodedMessage, error) {
	for {
		msg, err := d.reader.NextMessage()
		if errors.Is(err, io.EOF) {
			return nil, io.EOF
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			// Обрыв на середине сообщения — допустимый конец файла.
			d.truncated = true
			return nil, io.EOF
		}
		if err != nil {
			return nil, err
		}

		d.total++
		d.counts[msg.Type]++

		switch msg.Type {
		case MsgFormat:
			format, err := ParseFormatMessage(msg.Data)
			if err != nil {
				d.problems++
				continue
			}
			d.decoder.AddFormat(format)

		case MsgAddLogged:
			sub, err := ParseSubscriptionMessage(msg.Data)
			if err != nil {
				d.problems++
				continue
			}
			d.decoder.AddSubscription(sub)

		case MsgData:
			if len(msg.Data) < 2 {
				d.problems++
				continue
			}
			msgID := binary.LittleEndian.Uint16(msg.Data[:2])
			record, err := d.decoder.Decode(msgID, msg.Data[2:])
			if err != nil {
				d.problems++
				continue
			}
			return record, nil
		}
	}
}
