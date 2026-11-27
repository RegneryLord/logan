package parser

import (
	"encoding/binary"
	"math"
	"testing"
)

// --- помощники для сборки бинарных данных ---

func le16(v uint16) []byte {
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, v)
	return b
}

func le32(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

func le64(v uint64) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, v)
	return b
}

func lef32(v float32) []byte {
	return le32(math.Float32bits(v))
}

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// newTestDecoder собирает декодер с одним-двумя форматами.
func newTestDecoder(t *testing.T, formats ...string) *Decoder {
	t.Helper()

	decoder := NewDecoder()
	for _, raw := range formats {
		format, err := ParseFormatMessage([]byte(raw))
		if err != nil {
			t.Fatalf("формат %q: %v", raw, err)
		}
		decoder.AddFormat(format)
	}
	return decoder
}

func TestParseSubscriptionMessage(t *testing.T) {
	payload := cat([]byte{0x02}, le16(7), []byte("battery_status\x00"))
	sub, err := ParseSubscriptionMessage(payload)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	if sub.MsgID != 7 || sub.MultiID != 2 || sub.Name != "battery_status" {
		t.Errorf("подписка = %+v", sub)
	}

	if _, err := ParseSubscriptionMessage([]byte{0x00, 0x01}); err == nil {
		t.Error("ожидали ошибку для короткой подписки")
	}
}

func TestDecodeBatteryStatus(t *testing.T) {
	decoder := newTestDecoder(t,
		"battery_status:uint64_t timestamp;float voltage_filtered;float current_filtered;uint8_t[2] _padding0;")
	decoder.AddSubscription(Subscription{MsgID: 7, Name: "battery_status"})

	data := cat(
		le64(1_700_000_000_000_000),
		lef32(12.41),
		lef32(15.3),
		[]byte{0xAA, 0xBB},
	)

	msg, err := decoder.Decode(7, data)
	if err != nil {
		t.Fatalf("декодирование: %v", err)
	}
	if msg.Name != "battery_status" {
		t.Errorf("Name = %q", msg.Name)
	}
	if len(msg.Fields) != 3 {
		t.Fatalf("полей %d, хотели 3 (padding не должен попадать): %+v", len(msg.Fields), msg.Fields)
	}

	if ts, ok := msg.Field("timestamp"); !ok || ts.Value != uint64(1_700_000_000_000_000) {
		t.Errorf("timestamp = %+v", ts)
	}

	voltage, ok := msg.Field("voltage_filtered")
	if !ok {
		t.Fatal("нет поля voltage_filtered")
	}
	v, ok := voltage.Value.(float64)
	if !ok || math.Abs(v-12.41) > 1e-6 {
		t.Errorf("voltage_filtered = %v", voltage.Value)
	}

	current, _ := msg.Field("current_filtered")
	c := current.Value.(float64)
	if math.Abs(c-15.3) > 1e-5 {
		t.Errorf("current_filtered = %v, хотели 15.3", c)
	}
}

func TestDecodeQuaternion(t *testing.T) {
	decoder := newTestDecoder(t, "vehicle_attitude:uint64_t timestamp;float[4] q;")
	decoder.AddSubscription(Subscription{MsgID: 3, Name: "vehicle_attitude"})

	data := cat(le64(42), lef32(1), lef32(0), lef32(0), lef32(0))
	msg, err := decoder.Decode(3, data)
	if err != nil {
		t.Fatalf("декодирование: %v", err)
	}

	q, ok := msg.Field("q")
	if !ok {
		t.Fatal("нет поля q")
	}
	array, ok := q.Value.([]any)
	if !ok || len(array) != 4 {
		t.Fatalf("q = %#v", q.Value)
	}
	want := []float64{1, 0, 0, 0}
	for i, w := range want {
		if math.Abs(array[i].(float64)-w) > 1e-6 {
			t.Errorf("q[%d] = %v, хотели %v", i, array[i], w)
		}
	}
}

func TestDecodeNestedFormats(t *testing.T) {
	decoder := newTestDecoder(t,
		"inner:uint8_t a;uint16_t b;",
		"outer:uint64_t timestamp;inner one;inner[2] many;",
	)
	decoder.AddSubscription(Subscription{MsgID: 1, Name: "outer"})

	data := cat(
		le64(100),
		[]byte{0x01}, le16(2),
		[]byte{0x03}, le16(4),
		[]byte{0x05}, le16(6),
	)

	msg, err := decoder.Decode(1, data)
	if err != nil {
		t.Fatalf("декодирование: %v", err)
	}
	if len(msg.Fields) != 3 {
		t.Fatalf("полей %d, хотели 3", len(msg.Fields))
	}

	one, _ := msg.Field("one")
	oneFields, ok := one.Value.([]FieldValue)
	if !ok || len(oneFields) != 2 {
		t.Fatalf("one = %#v", one.Value)
	}
	if oneFields[0].Value != uint64(1) || oneFields[1].Value != uint64(2) {
		t.Errorf("one = %+v", oneFields)
	}

	many, _ := msg.Field("many")
	manyArray, ok := many.Value.([]any)
	if !ok || len(manyArray) != 2 {
		t.Fatalf("many = %#v", many.Value)
	}
	second := manyArray[1].([]FieldValue)
	if second[0].Value != uint64(5) || second[1].Value != uint64(6) {
		t.Errorf("many[1] = %+v", second)
	}
}

func TestDecodeCharArray(t *testing.T) {
	decoder := newTestDecoder(t, "info:char[8] name;")
	decoder.AddSubscription(Subscription{MsgID: 1, Name: "info"})

	msg, err := decoder.Decode(1, []byte("PX4\x00\x00\x00\x00\x00"))
	if err != nil {
		t.Fatalf("декодирование: %v", err)
	}
	name, _ := msg.Field("name")
	if name.Value != "PX4" {
		t.Errorf("name = %q, хотели PX4", name.Value)
	}
}

func TestDecodeTrailingPaddingOmitted(t *testing.T) {
	decoder := newTestDecoder(t, "small:uint16_t a;uint8_t[3] _padding0;")
	decoder.AddSubscription(Subscription{MsgID: 1, Name: "small"})

	msg, err := decoder.Decode(1, []byte{0x05, 0x00})
	if err != nil {
		t.Fatalf("декодирование: %v", err)
	}
	if len(msg.Fields) != 1 || msg.Fields[0].Name != "a" {
		t.Errorf("поля = %+v", msg.Fields)
	}
}

func TestDecodeErrors(t *testing.T) {
	t.Run("нет подписки", func(t *testing.T) {
		decoder := newTestDecoder(t, "topic:uint8_t a;")
		if _, err := decoder.Decode(42, []byte{0x00}); err == nil {
			t.Fatal("ожидали ошибку")
		}
	})

	t.Run("нет формата", func(t *testing.T) {
		decoder := NewDecoder()
		decoder.AddSubscription(Subscription{MsgID: 1, Name: "missing"})
		if _, err := decoder.Decode(1, []byte{0x00}); err == nil {
			t.Fatal("ожидали ошибку")
		}
	})

	t.Run("нехватка данных", func(t *testing.T) {
		decoder := newTestDecoder(t, "topic:uint32_t value;")
		decoder.AddSubscription(Subscription{MsgID: 1, Name: "topic"})
		if _, err := decoder.Decode(1, []byte{0x01, 0x02}); err == nil {
			t.Fatal("ожидали ошибку")
		}
	})

	t.Run("циклическая ссылка", func(t *testing.T) {
		decoder := newTestDecoder(t, "a:b field;", "b:a field;")
		decoder.AddSubscription(Subscription{MsgID: 1, Name: "a"})
		if _, err := decoder.Decode(1, make([]byte, 16)); err == nil {
			t.Fatal("ожидали ошибку цикла")
		}
	})
}
