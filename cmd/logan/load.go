package main

import (
	"errors"
	"fmt"
	"os"

	"logan/internal/parser"
)

// openLogFile проверяет путь и открывает файл лога.
// Ошибки формулируются так, чтобы их можно было показать пользователю как есть.
func openLogFile(path string) (*os.File, error) {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("файл не найден: %s", path)
	case errors.Is(err, os.ErrPermission):
		return nil, fmt.Errorf("нет доступа к файлу: %s", path)
	case err != nil:
		return nil, fmt.Errorf("не удалось проверить файл %s: %w", path, err)
	case info.IsDir():
		return nil, fmt.Errorf("указан каталог, а не файл: %s", path)
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть файл %s: %w", path, err)
	}

	return f, nil
}

// detectULog сообщает, начинается ли файл с сигнатуры ULog.
func detectULog(path string) (bool, error) {
	f, err := openLogFile(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	return parser.DetectULog(f)
}

// loadRecords открывает файл и разбирает его как CSV-лог.
func loadRecords(path string) ([]parser.Record, error) {
	f, err := openLogFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var p parser.Parser = parser.NewCSVParser()
	records, err := p.Parse(f)
	if err != nil {
		if errors.Is(err, parser.ErrEmptySource) {
			return nil, fmt.Errorf("%s: файл пуст", path)
		}
		return nil, fmt.Errorf("ошибка разбора %s: %w", path, err)
	}

	return records, nil
}
