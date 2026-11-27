package parser

import (
	"fmt"
	"strconv"
	"strings"
)

// basicTypes — размеры базовых типов ULog в байтах.
var basicTypes = map[string]int{
	"int8_t":   1,
	"uint8_t":  1,
	"int16_t":  2,
	"uint16_t": 2,
	"int32_t":  4,
	"uint32_t": 4,
	"int64_t":  8,
	"uint64_t": 8,
	"float":    4,
	"double":   8,
	"bool":     1,
	"char":     1,
}

// Format — описание сообщения из 'F'-сообщения ULog.
type Format struct {
	// Name — имя топика, например "battery_status".
	Name string
	// Fields — поля в порядке следования в бинарных данных.
	Fields []Field
}

// Field — поле формата.
type Field struct {
	// Name — имя поля.
	Name string
	// TypeName — базовый тип (int32_t, float, ...) или имя вложенного формата.
	TypeName string
	// ArrayLen — длина массива; 0 означает скалярное поле.
	ArrayLen int
}

// IsPadding сообщает, служебное ли это поле выравнивания.
func (f Field) IsPadding() bool {
	return strings.HasPrefix(f.Name, "_padding")
}

// ParseFormatMessage разбирает полезную нагрузку 'F'-сообщения вида
// "battery_status:uint64_t timestamp;float voltage_filtered;".
func ParseFormatMessage(payload []byte) (*Format, error) {
	raw := strings.Trim(string(payload), "\x00 \t\r\n")
	if raw == "" {
		return nil, fmt.Errorf("пустой формат")
	}

	colon := strings.IndexByte(raw, ':')
	if colon <= 0 {
		return nil, fmt.Errorf("формат %q: нет «имя_топика:»", raw)
	}

	name := strings.TrimSpace(raw[:colon])
	if err := validateTopicName(name); err != nil {
		return nil, err
	}

	body := strings.TrimSpace(raw[colon+1:])
	body = strings.TrimSuffix(body, ";")
	if body == "" {
		return nil, fmt.Errorf("формат %q: нет полей", name)
	}

	var fields []Field
	for _, chunk := range strings.Split(body, ";") {
		chunk = strings.TrimSpace(chunk)
		if chunk == "" {
			continue
		}
		field, err := parseField(chunk)
		if err != nil {
			return nil, fmt.Errorf("формат %q: %w", name, err)
		}
		fields = append(fields, field)
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("формат %q: нет полей", name)
	}

	return &Format{Name: name, Fields: fields}, nil
}

// parseField разбирает "float[4] q" в Field.
func parseField(chunk string) (Field, error) {
	parts := strings.Fields(chunk)
	if len(parts) != 2 {
		return Field{}, fmt.Errorf("поле %q: ожидали «тип имя»", chunk)
	}

	typeName, arrayLen, err := parseTypeToken(parts[0])
	if err != nil {
		return Field{}, err
	}
	fieldName := parts[1]
	if fieldName == "" {
		return Field{}, fmt.Errorf("поле %q: пустое имя", chunk)
	}

	return Field{Name: fieldName, TypeName: typeName, ArrayLen: arrayLen}, nil
}

// parseTypeToken разбирает "float" или "float[4]" на имя типа и длину массива.
func parseTypeToken(token string) (string, int, error) {
	open := strings.IndexByte(token, '[')
	if open < 0 {
		if token == "" {
			return "", 0, fmt.Errorf("пустой тип")
		}
		return token, 0, nil
	}

	if !strings.HasSuffix(token, "]") || open == 0 {
		return "", 0, fmt.Errorf("тип %q: некорректный массив", token)
	}
	name := token[:open]
	length, err := strconv.Atoi(token[open+1 : len(token)-1])
	if err != nil || length <= 0 {
		return "", 0, fmt.Errorf("тип %q: некорректная длина массива", token)
	}

	return name, length, nil
}

// validateTopicName проверяет имя топика по допустимым символам спецификации.
func validateTopicName(name string) error {
	if name == "" {
		return fmt.Errorf("пустое имя топика")
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '_', r == '-', r == '/':
		default:
			return fmt.Errorf("имя топика %q: недопустимый символ %q", name, r)
		}
	}
	return nil
}
