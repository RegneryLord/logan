// Package storage хранит сводки полётов в базе SQLite.
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	// Драйвер SQLite на чистом Go — сборка не требует cgo.
	_ "modernc.org/sqlite"
)

// Flight — сохранённая сводка одного полёта.
type Flight struct {
	ID          int64
	FileName    string
	Date        time.Time
	Duration    time.Duration
	MaxAltitude float64
	MaxSpeed    float64
	MinVoltage  float64
	AvgSpeed    float64
}

// Store — обёртка над пулом соединений SQLite.
type Store struct {
	db   *sql.DB
	path string
}

const createFlightsTable = `
CREATE TABLE IF NOT EXISTS flights (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    file_name    TEXT    NOT NULL,
    date         TEXT    NOT NULL,
    duration     REAL    NOT NULL,
    max_altitude REAL    NOT NULL,
    max_speed    REAL    NOT NULL,
    min_voltage  REAL    NOT NULL,
    avg_speed    REAL    NOT NULL DEFAULT 0
);`

// addAvgSpeed — миграция баз, созданных до появления колонки avg_speed.
const addAvgSpeed = `ALTER TABLE flights ADD COLUMN avg_speed REAL NOT NULL DEFAULT 0;`

const createDateIndex = `
CREATE INDEX IF NOT EXISTS idx_flights_date ON flights(date);`

// Open открывает (при необходимости создаёт) базу по пути path и
// применяет схему. Вызывающий обязан закрыть Store.
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("пустой путь к базе данных")
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("открытие БД %s: %w", path, err)
	}

	// SQLite пишет в один момент времени; одно соединение избавляет
	// от ошибок "database is locked" при параллельных запросах.
	db.SetMaxOpenConns(1)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	for _, pragma := range []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA busy_timeout = 5000;",
	} {
		if _, err := db.ExecContext(ctx, pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("настройка БД %s: %w", path, err)
		}
	}

	for _, stmt := range []string{createFlightsTable, createDateIndex} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			db.Close()
			return nil, fmt.Errorf("создание схемы БД %s: %w", path, err)
		}
	}

	store := &Store{db: db, path: path}
	if err := store.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("миграция БД %s: %w", path, err)
	}

	return store, nil
}

// migrate добавляет колонки, появившиеся после первой версии схемы.
// Каждая миграция идемпотентна: колонка добавляется только если её нет.
func (s *Store) migrate(ctx context.Context) error {
	columns, err := s.tableColumns(ctx, "flights")
	if err != nil {
		return err
	}

	if !columns["avg_speed"] {
		if _, err := s.db.ExecContext(ctx, addAvgSpeed); err != nil {
			return fmt.Errorf("добавление колонки avg_speed: %w", err)
		}
	}

	return nil
}

// tableColumns возвращает множество имён колонок таблицы.
func (s *Store) tableColumns(ctx context.Context, table string) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return nil, fmt.Errorf("чтение схемы таблицы %s: %w", table, err)
	}
	defer rows.Close()

	columns := make(map[string]bool)
	for rows.Next() {
		var (
			cid       int
			name      string
			colType   string
			notNull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dfltValue, &pk); err != nil {
			return nil, fmt.Errorf("чтение колонки таблицы %s: %w", table, err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("чтение схемы таблицы %s: %w", table, err)
	}

	return columns, nil
}

// Close закрывает базу.
func (s *Store) Close() error {
	return s.db.Close()
}

// Path возвращает путь к файлу базы.
func (s *Store) Path() string {
	return s.path
}

// SaveFlight сохраняет сводку и возвращает её идентификатор.
func (s *Store) SaveFlight(ctx context.Context, f Flight) (int64, error) {
	if strings.TrimSpace(f.FileName) == "" {
		return 0, errors.New("пустое имя файла полёта")
	}

	const query = `
INSERT INTO flights (file_name, date, duration, max_altitude, max_speed, min_voltage, avg_speed)
VALUES (?, ?, ?, ?, ?, ?, ?)`

	res, err := s.db.ExecContext(ctx, query,
		f.FileName,
		f.Date.UTC().Format(time.RFC3339Nano),
		f.Duration.Seconds(),
		f.MaxAltitude,
		f.MaxSpeed,
		f.MinVoltage,
		f.AvgSpeed,
	)
	if err != nil {
		return 0, fmt.Errorf("сохранение полёта %s: %w", f.FileName, err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("идентификатор сохранённого полёта: %w", err)
	}

	return id, nil
}

// ListFlights возвращает все полёты, начиная с самых новых.
func (s *Store) ListFlights(ctx context.Context) ([]Flight, error) {
	const query = `
SELECT id, file_name, date, duration, max_altitude, max_speed, min_voltage, avg_speed
FROM flights
ORDER BY date DESC, id DESC`

	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("выборка полётов: %w", err)
	}
	defer rows.Close()

	var flights []Flight
	for rows.Next() {
		var (
			f         Flight
			dateRaw   string
			durationS float64
		)
		if err := rows.Scan(
			&f.ID,
			&f.FileName,
			&dateRaw,
			&durationS,
			&f.MaxAltitude,
			&f.MaxSpeed,
			&f.MinVoltage,
			&f.AvgSpeed,
		); err != nil {
			return nil, fmt.Errorf("чтение строки полёта: %w", err)
		}

		date, err := time.Parse(time.RFC3339Nano, dateRaw)
		if err != nil {
			return nil, fmt.Errorf("полёт %d: разбор даты %q: %w", f.ID, dateRaw, err)
		}
		f.Date = date
		f.Duration = time.Duration(durationS * float64(time.Second))

		flights = append(flights, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("чтение полётов: %w", err)
	}

	return flights, nil
}
