package storage

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()

	store, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("не удалось открыть БД: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("закрытие БД: %v", err)
		}
	})

	return store
}

func TestSaveAndListFlights(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	older := Flight{
		FileName:    "flight_01.csv",
		Date:        time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC),
		Duration:    90 * time.Second,
		MaxAltitude: 125.2,
		MaxSpeed:    16.9,
		MinVoltage:  12.45,
		AvgSpeed:    16.06,
	}
	newer := Flight{
		FileName:    "flight_02.csv",
		Date:        time.Date(2024, 6, 2, 12, 30, 0, 0, time.UTC),
		Duration:    1500 * time.Millisecond,
		MaxAltitude: 300,
		MaxSpeed:    27.5,
		MinVoltage:  11.9,
		AvgSpeed:    21.4,
	}

	for _, f := range []Flight{older, newer} {
		if _, err := store.SaveFlight(ctx, f); err != nil {
			t.Fatalf("сохранение %s: %v", f.FileName, err)
		}
	}

	flights, err := store.ListFlights(ctx)
	if err != nil {
		t.Fatalf("выборка полётов: %v", err)
	}
	if len(flights) != 2 {
		t.Fatalf("получили %d полётов, хотели 2", len(flights))
	}

	// Свежие полёты идут первыми.
	got := flights[0]
	if got.FileName != newer.FileName {
		t.Errorf("первым должен идти %s, получили %s", newer.FileName, got.FileName)
	}
	if got.ID == 0 {
		t.Error("ID не заполнен")
	}
	if !got.Date.Equal(newer.Date) {
		t.Errorf("Date = %v, хотели %v", got.Date, newer.Date)
	}
	if got.Duration != newer.Duration {
		t.Errorf("Duration = %v, хотели %v", got.Duration, newer.Duration)
	}
	if got.MaxAltitude != newer.MaxAltitude || got.MaxSpeed != newer.MaxSpeed {
		t.Errorf("числовые метрики не совпали: %+v", got)
	}
	if got.MinVoltage != newer.MinVoltage {
		t.Errorf("MinVoltage = %v, хотели %v", got.MinVoltage, newer.MinVoltage)
	}
	if got.AvgSpeed != newer.AvgSpeed {
		t.Errorf("AvgSpeed = %v, хотели %v", got.AvgSpeed, newer.AvgSpeed)
	}

	if flights[1].FileName != older.FileName {
		t.Errorf("вторым должен идти %s, получили %s", older.FileName, flights[1].FileName)
	}
}

func TestListFlightsEmpty(t *testing.T) {
	store := newTestStore(t)

	flights, err := store.ListFlights(context.Background())
	if err != nil {
		t.Fatalf("выборка полётов: %v", err)
	}
	if len(flights) != 0 {
		t.Errorf("получили %d полётов, хотели 0", len(flights))
	}
}

func TestSaveFlightValidation(t *testing.T) {
	store := newTestStore(t)

	if _, err := store.SaveFlight(context.Background(), Flight{}); err == nil {
		t.Fatal("ожидали ошибку для пустого имени файла")
	}
}

// TestPersistence проверяет, что данные переживают переоткрытие базы.
func TestPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "persist.db")
	ctx := context.Background()

	store, err := Open(path)
	if err != nil {
		t.Fatalf("открытие БД: %v", err)
	}
	saved := Flight{
		FileName:    "flight.csv",
		Date:        time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC),
		Duration:    time.Minute,
		MaxAltitude: 100,
		MaxSpeed:    10,
		MinVoltage:  12,
		AvgSpeed:    9.5,
	}
	if _, err := store.SaveFlight(ctx, saved); err != nil {
		t.Fatalf("сохранение: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("закрытие: %v", err)
	}

	store, err = Open(path)
	if err != nil {
		t.Fatalf("повторное открытие БД: %v", err)
	}
	defer store.Close()

	flights, err := store.ListFlights(ctx)
	if err != nil {
		t.Fatalf("выборка после переоткрытия: %v", err)
	}
	if len(flights) != 1 || flights[0].FileName != saved.FileName {
		t.Fatalf("после переоткрытия получили %+v", flights)
	}
	if flights[0].AvgSpeed != saved.AvgSpeed {
		t.Errorf("AvgSpeed после переоткрытия = %v, хотели %v", flights[0].AvgSpeed, saved.AvgSpeed)
	}
}

// TestMigrationAddsAvgSpeed проверяет миграцию базы, созданной без avg_speed.
func TestMigrationAddsAvgSpeed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	ctx := context.Background()

	// Готовим БД со старой схемой и одной строкой данных.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("создание старой БД: %v", err)
	}
	const oldSchema = `
CREATE TABLE flights (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    file_name    TEXT    NOT NULL,
    date         TEXT    NOT NULL,
    duration     REAL    NOT NULL,
    max_altitude REAL    NOT NULL,
    max_speed    REAL    NOT NULL,
    min_voltage  REAL    NOT NULL
);`
	if _, err := raw.Exec(oldSchema); err != nil {
		raw.Close()
		t.Fatalf("старая схема: %v", err)
	}
	if _, err := raw.Exec(`
INSERT INTO flights (file_name, date, duration, max_altitude, max_speed, min_voltage)
VALUES ('old.csv', '2024-05-01T10:00:00Z', 60, 100, 10, 12)`); err != nil {
		raw.Close()
		t.Fatalf("данные старой БД: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("закрытие старой БД: %v", err)
	}

	// Open должен применить миграцию.
	store, err := Open(path)
	if err != nil {
		t.Fatalf("открытие после миграции: %v", err)
	}
	defer store.Close()

	flights, err := store.ListFlights(ctx)
	if err != nil {
		t.Fatalf("выборка после миграции: %v", err)
	}
	if len(flights) != 1 {
		t.Fatalf("получили %d полётов, хотели 1", len(flights))
	}
	if flights[0].AvgSpeed != 0 {
		t.Errorf("старая строка: AvgSpeed = %v, хотели 0", flights[0].AvgSpeed)
	}

	// Новая запись уже пишет avg_speed.
	newFlight := Flight{
		FileName:    "new.csv",
		Date:        time.Date(2024, 6, 1, 10, 0, 0, 0, time.UTC),
		Duration:    time.Minute,
		MaxAltitude: 200,
		MaxSpeed:    20,
		MinVoltage:  11.5,
		AvgSpeed:    17.25,
	}
	if _, err := store.SaveFlight(ctx, newFlight); err != nil {
		t.Fatalf("сохранение после миграции: %v", err)
	}

	flights, err = store.ListFlights(ctx)
	if err != nil {
		t.Fatalf("повторная выборка: %v", err)
	}
	if len(flights) != 2 || flights[0].AvgSpeed != newFlight.AvgSpeed {
		t.Fatalf("после миграции получили %+v", flights)
	}
}
