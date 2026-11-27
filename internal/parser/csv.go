package parser

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Ожидаемые заголовки CSV-лога.
const (
	colTime     = "time"
	colAltitude = "altitude"
	colSpeed    = "speed"
	colVoltage  = "voltage"
)

// timeLayouts — форматы времени, которые понимает CSVParser (по порядку).
var timeLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02 15:04:05.000",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04:05.000",
	"2006-01-02T15:04:05",
	"02.01.2006 15:04:05",
}

// CSVParser разбирает CSV с колонками time, altitude, speed, voltage.
// Порядок колонок произвольный, регистр заголовков не важен.
type CSVParser struct{}

// NewCSVParser создаёт парсер CSV-логов.
func NewCSVParser() *CSVParser {
	return &CSVParser{}
}

// Parse читает CSV целиком и возвращает записи.
// Ошибка содержит номер строки файла и имя проблемной колонки.
func (p *CSVParser) Parse(r io.Reader) ([]Record, error) {
	reader := csv.NewReader(r)
	reader.TrimLeadingSpace = true

	header, err := reader.Read()
	if err == io.EOF {
		return nil, ErrEmptySource
	}
	if err != nil {
		return nil, fmt.Errorf("чтение заголовка: %w", err)
	}

	idx, err := headerIndex(header)
	if err != nil {
		return nil, err
	}

	var records []Record
	for line := 2; ; line++ {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("строка %d: %w", line, err)
		}
		if isBlankRow(row) {
			continue
		}

		rec, err := parseRow(row, idx, line)
		if err != nil {
			return nil, err
		}
		records = append(records, rec)
	}

	return records, nil
}

// headerIndex сопоставляет имя колонки её позиции в строке заголовка.
func headerIndex(header []string) (map[string]int, error) {
	idx := make(map[string]int, len(header))
	for i, name := range header {
		name = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\uFEFF")))
		if name == "" {
			continue
		}
		if _, dup := idx[name]; !dup {
			idx[name] = i
		}
	}

	var missing []string
	for _, col := range []string{colTime, colAltitude, colSpeed, colVoltage} {
		if _, ok := idx[col]; !ok {
			missing = append(missing, col)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("в заголовке нет колонок: %s", strings.Join(missing, ", "))
	}

	return idx, nil
}

// parseRow разбирает одну строку данных, используя позиции колонок из idx.
func parseRow(row []string, idx map[string]int, line int) (Record, error) {
	field := func(col string) (string, error) {
		i := idx[col]
		if i >= len(row) {
			return "", fmt.Errorf("строка %d: колонка %q отсутствует", line, col)
		}
		return strings.TrimSpace(row[i]), nil
	}

	rawTime, err := field(colTime)
	if err != nil {
		return Record{}, err
	}
	ts, err := parseTime(rawTime)
	if err != nil {
		return Record{}, fmt.Errorf("строка %d: колонка %q: %w", line, colTime, err)
	}

	var rec Record
	rec.Time = ts

	for _, f := range []struct {
		col string
		dst *float64
	}{
		{colAltitude, &rec.Altitude},
		{colSpeed, &rec.Speed},
		{colVoltage, &rec.Voltage},
	} {
		raw, err := field(f.col)
		if err != nil {
			return Record{}, err
		}
		v, err := parseFloat(raw)
		if err != nil {
			return Record{}, fmt.Errorf("строка %d: колонка %q: %w", line, f.col, err)
		}
		*f.dst = v
	}

	return rec, nil
}

// parseTime пробует известные форматы времени.
func parseTime(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, fmt.Errorf("пустое значение времени")
	}
	for _, layout := range timeLayouts {
		if ts, err := time.Parse(layout, raw); err == nil {
			return ts, nil
		}
	}
	return time.Time{}, fmt.Errorf("неизвестный формат времени %q", raw)
}

// parseFloat принимает числа с точкой или запятой в качестве разделителя.
func parseFloat(raw string) (float64, error) {
	if raw == "" {
		return 0, fmt.Errorf("пустое значение")
	}
	if v, err := strconv.ParseFloat(raw, 64); err == nil {
		return v, nil
	}
	if v, err := strconv.ParseFloat(strings.Replace(raw, ",", ".", 1), 64); err == nil {
		return v, nil
	}
	return 0, fmt.Errorf("не число: %q", raw)
}

// isBlankRow сообщает, состоит ли строка только из пустых полей.
func isBlankRow(row []string) bool {
	for _, f := range row {
		if strings.TrimSpace(f) != "" {
			return false
		}
	}
	return true
}
