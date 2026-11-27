package parser

import "testing"

func TestParseFormatMessage(t *testing.T) {
	format, err := ParseFormatMessage([]byte(
		"battery_status:uint64_t timestamp;float voltage_filtered;float current_filtered;"))
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if format.Name != "battery_status" {
		t.Errorf("Name = %q, хотели battery_status", format.Name)
	}
	if len(format.Fields) != 3 {
		t.Fatalf("полей %d, хотели 3", len(format.Fields))
	}

	want := []Field{
		{Name: "timestamp", TypeName: "uint64_t", ArrayLen: 0},
		{Name: "voltage_filtered", TypeName: "float", ArrayLen: 0},
		{Name: "current_filtered", TypeName: "float", ArrayLen: 0},
	}
	for i, w := range want {
		if format.Fields[i] != w {
			t.Errorf("поле %d = %+v, хотели %+v", i, format.Fields[i], w)
		}
	}
}

func TestParseFormatMessageArraysAndPadding(t *testing.T) {
	format, err := ParseFormatMessage([]byte(
		"vehicle_attitude:uint64_t timestamp;float[4] q;uint8_t[3] _padding0;"))
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	q := format.Fields[1]
	if q.ArrayLen != 4 || q.TypeName != "float" {
		t.Errorf("q = %+v, хотели float[4]", q)
	}
	if !format.Fields[2].IsPadding() {
		t.Error("_padding0 не распознан как padding")
	}
}

func TestParseFormatMessageTrailingNul(t *testing.T) {
	format, err := ParseFormatMessage([]byte("topic:uint8_t a;\x00"))
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if len(format.Fields) != 1 || format.Fields[0].Name != "a" {
		t.Errorf("получили %+v", format.Fields)
	}
}

func TestParseFormatMessageNested(t *testing.T) {
	format, err := ParseFormatMessage([]byte("outer:uint64_t timestamp;inner[2] items;"))
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	items := format.Fields[1]
	if items.TypeName != "inner" || items.ArrayLen != 2 {
		t.Errorf("items = %+v, хотели inner[2]", items)
	}
}

func TestParseFormatMessageInvalid(t *testing.T) {
	tests := []struct {
		name    string
		payload string
	}{
		{"пустая строка", ""},
		{"нет двоеточия", "battery_status"},
		{"пустое имя", ":uint8_t a;"},
		{"нет полей", "topic:"},
		{"поле без имени", "topic:uint8_t;"},
		{"нулевая длина массива", "topic:uint8_t[0] a;"},
		{"незакрытый массив", "topic:uint8_t[4 a;"},
		{"недопустимое имя топика", "bad name:uint8_t a;"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseFormatMessage([]byte(tc.payload)); err == nil {
				t.Fatalf("ожидали ошибку для %q", tc.payload)
			}
		})
	}
}
