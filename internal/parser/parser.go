// Package parser содержит разбор логов БПЛА в набор записей телеметрии.
package parser

import (
	"errors"
	"io"
	"time"
)

// Record — одна запись телеметрии БПЛА (строка лога).
type Record struct {
	Time     time.Time
	Altitude float64
	Speed    float64
	Voltage  float64
}

// ErrEmptySource возвращается, когда в источнике нет данных (пустой файл).
var ErrEmptySource = errors.New("источник пуст")

// Parser превращает поток лога в последовательность записей.
// Реализации не должны закрывать переданный io.Reader.
type Parser interface {
	Parse(r io.Reader) ([]Record, error)
}
