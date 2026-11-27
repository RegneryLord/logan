package parser

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
)

// Subscription — подписка на топик из 'A'-сообщения.
type Subscription struct {
	// MsgID — идентификатор, который используется в 'D'-сообщениях.
	MsgID uint16
	// MultiID — номер экземпляра топика (0 для первого).
	MultiID uint8
	// Name — имя топика, совпадает с именем в 'F'-сообщении.
	Name string
}

// ParseSubscriptionMessage разбирает полезную нагрузку 'A'-сообщения:
// multi_id (1 байт), msg_id (2 байта), имя топика.
func ParseSubscriptionMessage(payload []byte) (Subscription, error) {
	if len(payload) < 4 {
		return Subscription{}, fmt.Errorf("подписка: нужно минимум 4 байта, получили %d", len(payload))
	}

	name := strings.Trim(string(payload[3:]), "\x00")
	name = strings.TrimSpace(name)
	if name == "" {
		return Subscription{}, fmt.Errorf("подписка: пустое имя топика")
	}

	return Subscription{
		MultiID: payload[0],
		MsgID:   binary.LittleEndian.Uint16(payload[1:3]),
		Name:    name,
	}, nil
}

// FieldValue — декодированное значение поля.
type FieldValue struct {
	Name  string
	Value any // float64, int64, uint64, bool, string, []any или []FieldValue
}

// DecodedMessage — декодированное 'D'-сообщение.
type DecodedMessage struct {
	Name    string
	MsgID   uint16
	MultiID uint8
	Fields  []FieldValue
}

// Field ищет поле по имени.
func (m *DecodedMessage) Field(name string) (FieldValue, bool) {
	for _, f := range m.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return FieldValue{}, false
}

// fieldLayout — поле вместе с рассчитанным смещением и размером.
type fieldLayout struct {
	Field
	Offset int
	Size   int
}

// Decoder накапливает форматы и подписки и декодирует данные.
type Decoder struct {
	formats map[string]*Format
	subs    map[uint16]Subscription

	layouts  map[string][]fieldLayout
	sizes    map[string]int
	building map[string]bool
}

// NewDecoder создаёт пустой декодер.
func NewDecoder() *Decoder {
	return &Decoder{
		formats:  make(map[string]*Format),
		subs:     make(map[uint16]Subscription),
		layouts:  make(map[string][]fieldLayout),
		sizes:    make(map[string]int),
		building: make(map[string]bool),
	}
}

// AddFormat регистрирует формат. Повторная регистрация заменяет старый.
func (d *Decoder) AddFormat(format *Format) {
	if format == nil {
		return
	}
	d.formats[format.Name] = format
	// Форматы могут ссылаться друг на друга, поэтому сбрасываем кэш разметки.
	d.layouts = make(map[string][]fieldLayout)
	d.sizes = make(map[string]int)
}

// AddSubscription регистрирует подписку.
func (d *Decoder) AddSubscription(sub Subscription) {
	d.subs[sub.MsgID] = sub
}

// Subscription возвращает подписку по msg_id.
func (d *Decoder) Subscription(msgID uint16) (Subscription, bool) {
	sub, ok := d.subs[msgID]
	return sub, ok
}

// Format возвращает формат по имени топика.
func (d *Decoder) Format(name string) (*Format, bool) {
	format, ok := d.formats[name]
	return format, ok
}

// Decode декодирует полезную нагрузку 'D'-сообщения (без двух байт msg_id).
func (d *Decoder) Decode(msgID uint16, data []byte) (*DecodedMessage, error) {
	sub, ok := d.subs[msgID]
	if !ok {
		return nil, fmt.Errorf("нет подписки для msg_id %d", msgID)
	}

	msg, err := d.decodeFormat(sub.Name, data)
	if err != nil {
		return nil, fmt.Errorf("топик %q (msg_id %d): %w", sub.Name, msgID, err)
	}

	msg.MsgID = msgID
	msg.MultiID = sub.MultiID
	return msg, nil
}

// decodeFormat декодирует запись указанного формата.
func (d *Decoder) decodeFormat(name string, data []byte) (*DecodedMessage, error) {
	layouts, total, err := d.layoutOf(name)
	if err != nil {
		return nil, err
	}
	if len(layouts) == 0 {
		return &DecodedMessage{Name: name}, nil
	}
	if len(data) < total {
		// Единственное допустимое усечение — отсутствующий хвостовой padding.
		if !(layouts[len(layouts)-1].IsPadding() && len(data) >= total-layouts[len(layouts)-1].Size) {
			return nil, fmt.Errorf("данных %d байт, формату %q нужно %d", len(data), name, total)
		}
	}

	fields := make([]FieldValue, 0, len(layouts))
	for i, layout := range layouts {
		if layout.IsPadding() {
			if layout.Offset+layout.Size > len(data) {
				// Нехватка допустима только для хвостового padding.
				if i != len(layouts)-1 {
					return nil, fmt.Errorf("недостаточно данных для поля %q", layout.Name)
				}
				break
			}
			continue
		}
		if layout.Offset+layout.Size > len(data) {
			return nil, fmt.Errorf("поле %q выходит за границу данных", layout.Name)
		}

		value, err := d.decodeValue(layout, data[layout.Offset:layout.Offset+layout.Size])
		if err != nil {
			return nil, fmt.Errorf("поле %q: %w", layout.Name, err)
		}
		fields = append(fields, FieldValue{Name: layout.Name, Value: value})
	}

	return &DecodedMessage{Name: name, Fields: fields}, nil
}

// decodeValue декодирует одно поле (возможно, массив или вложенную структуру).
func (d *Decoder) decodeValue(layout fieldLayout, raw []byte) (any, error) {
	if size, ok := basicTypes[layout.TypeName]; ok {
		if layout.ArrayLen > 0 {
			if layout.TypeName == "char" {
				return trimZero(string(raw)), nil
			}
			values := make([]any, 0, layout.ArrayLen)
			for i := 0; i < layout.ArrayLen; i++ {
				values = append(values, decodeBasic(layout.TypeName, raw[i*size:(i+1)*size]))
			}
			return values, nil
		}
		return decodeBasic(layout.TypeName, raw), nil
	}

	// Вложенный формат.
	if layout.ArrayLen > 0 {
		_, nestedSize, err := d.layoutOf(layout.TypeName)
		if err != nil {
			return nil, err
		}
		values := make([]any, 0, layout.ArrayLen)
		for i := 0; i < layout.ArrayLen; i++ {
			nested, err := d.decodeFormat(layout.TypeName, raw[i*nestedSize:(i+1)*nestedSize])
			if err != nil {
				return nil, err
			}
			values = append(values, nested.Fields)
		}
		return values, nil
	}

	nested, err := d.decodeFormat(layout.TypeName, raw)
	if err != nil {
		return nil, err
	}
	return nested.Fields, nil
}

// decodeBasic декодирует скалярное значение базового типа.
func decodeBasic(typeName string, raw []byte) any {
	switch typeName {
	case "int8_t":
		return int64(int8(raw[0]))
	case "uint8_t":
		return uint64(raw[0])
	case "int16_t":
		return int64(int16(binary.LittleEndian.Uint16(raw)))
	case "uint16_t":
		return uint64(binary.LittleEndian.Uint16(raw))
	case "int32_t":
		return int64(int32(binary.LittleEndian.Uint32(raw)))
	case "uint32_t":
		return uint64(binary.LittleEndian.Uint32(raw))
	case "int64_t":
		return int64(binary.LittleEndian.Uint64(raw))
	case "uint64_t":
		return binary.LittleEndian.Uint64(raw)
	case "float":
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(raw)))
	case "double":
		return math.Float64frombits(binary.LittleEndian.Uint64(raw))
	case "bool":
		return raw[0] != 0
	case "char":
		return trimZero(string(raw))
	default:
		return nil
	}
}

// layoutOf считает смещения и размеры полей формата (с кэшированием).
func (d *Decoder) layoutOf(name string) ([]fieldLayout, int, error) {
	if layouts, ok := d.layouts[name]; ok {
		return layouts, d.sizes[name], nil
	}

	format, ok := d.formats[name]
	if !ok {
		return nil, 0, fmt.Errorf("нет формата %q", name)
	}
	if d.building[name] {
		return nil, 0, fmt.Errorf("циклическая ссылка в формате %q", name)
	}
	d.building[name] = true
	defer delete(d.building, name)

	layouts := make([]fieldLayout, 0, len(format.Fields))
	offset := 0
	for _, field := range format.Fields {
		size, err := d.fieldSize(field)
		if err != nil {
			return nil, 0, fmt.Errorf("формат %q: поле %q: %w", name, field.Name, err)
		}
		layouts = append(layouts, fieldLayout{Field: field, Offset: offset, Size: size})
		offset += size
	}

	d.layouts[name] = layouts
	d.sizes[name] = offset
	return layouts, offset, nil
}

// fieldSize возвращает размер поля с учётом массива и вложенных форматов.
func (d *Decoder) fieldSize(field Field) (int, error) {
	if size, ok := basicTypes[field.TypeName]; ok {
		if field.ArrayLen > 0 {
			return size * field.ArrayLen, nil
		}
		return size, nil
	}

	_, size, err := d.layoutOf(field.TypeName)
	if err != nil {
		return 0, err
	}
	if field.ArrayLen > 0 {
		return size * field.ArrayLen, nil
	}
	return size, nil
}

// trimZero обрезает строку по первому нулевому байту.
func trimZero(s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return s[:i]
	}
	return s
}
