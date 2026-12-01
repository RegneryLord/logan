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
	// Anomalies — описание найденных проблем через запятую (пустая строка — норма).
	Anomalies string
}

// Sample — точка графика высоты, привязанная к полёту.
type Sample struct {
	Offset   time.Duration
	Altitude float64
}

// ErrFlightNotFound возвращается, когда полёта с таким id нет.
var ErrFlightNotFound = errors.New("полёт не найден")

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
    avg_speed    REAL    NOT NULL DEFAULT 0,
    anomalies    TEXT    NOT NULL DEFAULT ''
);`

// Миграции баз, созданных до появления новых колонок.
const (
	addAvgSpeed  = `ALTER TABLE flights ADD COLUMN avg_speed REAL NOT NULL DEFAULT 0;`
	addAnomalies = `ALTER TABLE flights ADD COLUMN anomalies TEXT NOT NULL DEFAULT '';`
)

const createDateIndex = `
CREATE INDEX IF NOT EXISTS idx_flights_date ON flights(date);`

// createSamplesTable хранит точки высоты для графика в карточке полёта.
const createSamplesTable = `
CREATE TABLE IF NOT EXISTS flight_samples (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    flight_id   INTEGER NOT NULL REFERENCES flights(id) ON DELETE CASCADE,
    time_offset REAL    NOT NULL,
    altitude    REAL    NOT NULL
);`

const createSamplesIndex = `
CREATE INDEX IF NOT EXISTS idx_flight_samples_flight ON flight_samples(flight_id);`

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

	for _, stmt := range []string{
		createFlightsTable,
		createDateIndex,
		createSamplesTable,
		createSamplesIndex,
	} {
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
	if !columns["anomalies"] {
		if _, err := s.db.ExecContext(ctx, addAnomalies); err != nil {
			return fmt.Errorf("добавление колонки anomalies: %w", err)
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

// SaveFlight сохраняет сводку без точек графика и возвращает её идентификатор.
func (s *Store) SaveFlight(ctx context.Context, f Flight) (int64, error) {
	return s.SaveFlightWithSamples(ctx, f, nil)
}

// SaveFlightWithSamples сохраняет сводку и точки графика одной транзакцией.
func (s *Store) SaveFlightWithSamples(ctx context.Context, f Flight, samples []Sample) (int64, error) {
	if strings.TrimSpace(f.FileName) == "" {
		return 0, errors.New("пустое имя файла полёта")
	}

	const insertFlight = `
INSERT INTO flights (file_name, date, duration, max_altitude, max_speed, min_voltage, avg_speed, anomalies)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("начало транзакции: %w", err)
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, insertFlight,
		f.FileName,
		f.Date.UTC().Format(time.RFC3339Nano),
		f.Duration.Seconds(),
		f.MaxAltitude,
		f.MaxSpeed,
		f.MinVoltage,
		f.AvgSpeed,
		f.Anomalies,
	)
	if err != nil {
		return 0, fmt.Errorf("сохранение полёта %s: %w", f.FileName, err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("идентификатор сохранённого полёта: %w", err)
	}

	if len(samples) > 0 {
		const insertSample = `
INSERT INTO flight_samples (flight_id, time_offset, altitude) VALUES (?, ?, ?)`

		stmt, err := tx.PrepareContext(ctx, insertSample)
		if err != nil {
			return 0, fmt.Errorf("подготовка вставки точек: %w", err)
		}
		defer stmt.Close()

		for _, sample := range samples {
			if _, err := stmt.ExecContext(ctx, id, sample.Offset.Seconds(), sample.Altitude); err != nil {
				return 0, fmt.Errorf("сохранение точки графика: %w", err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("фиксация полёта: %w", err)
	}

	return id, nil
}

// ListFlights возвращает все полёты, начиная с самых новых.
func (s *Store) ListFlights(ctx context.Context) ([]Flight, error) {
	const query = `
SELECT id, file_name, date, duration, max_altitude, max_speed, min_voltage, avg_speed, anomalies
FROM flights
ORDER BY date DESC, id DESC`

	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("выборка полётов: %w", err)
	}
	defer rows.Close()

	var flights []Flight
	for rows.Next() {
		flight, err := scanFlight(rows)
		if err != nil {
			return nil, fmt.Errorf("чтение строки полёта: %w", err)
		}
		flights = append(flights, flight)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("чтение полётов: %w", err)
	}

	return flights, nil
}

// GetFlight возвращает один полёт по идентификатору.
func (s *Store) GetFlight(ctx context.Context, id int64) (Flight, error) {
	const query = `
SELECT id, file_name, date, duration, max_altitude, max_speed, min_voltage, avg_speed, anomalies
FROM flights
WHERE id = ?`

	flight, err := scanFlight(s.db.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Flight{}, ErrFlightNotFound
	}
	if err != nil {
		return Flight{}, fmt.Errorf("полёт %d: %w", id, err)
	}

	return flight, nil
}

// ListFlightSamples возвращает точки графика высоты полёта по возрастанию времени.
func (s *Store) ListFlightSamples(ctx context.Context, flightID int64) ([]Sample, error) {
	const query = `
SELECT time_offset, altitude
FROM flight_samples
WHERE flight_id = ?
ORDER BY time_offset, id`

	rows, err := s.db.QueryContext(ctx, query, flightID)
	if err != nil {
		return nil, fmt.Errorf("выборка точек полёта %d: %w", flightID, err)
	}
	defer rows.Close()

	var samples []Sample
	for rows.Next() {
		var (
			sample    Sample
			offsetSec float64
		)
		if err := rows.Scan(&offsetSec, &sample.Altitude); err != nil {
			return nil, fmt.Errorf("чтение точки полёта %d: %w", flightID, err)
		}
		sample.Offset = time.Duration(offsetSec * float64(time.Second))
		samples = append(samples, sample)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("чтение точек полёта %d: %w", flightID, err)
	}

	return samples, nil
}

// rowScanner объединяет *sql.Row и *sql.Rows.
type rowScanner interface {
	Scan(dest ...any) error
}

// scanFlight читает одну строку полёта.
func scanFlight(row rowScanner) (Flight, error) {
	var (
		flight    Flight
		dateRaw   string
		durationS float64
	)

	if err := row.Scan(
		&flight.ID,
		&flight.FileName,
		&dateRaw,
		&durationS,
		&flight.MaxAltitude,
		&flight.MaxSpeed,
		&flight.MinVoltage,
		&flight.AvgSpeed,
		&flight.Anomalies,
	); err != nil {
		return Flight{}, err
	}

	date, err := time.Parse(time.RFC3339Nano, dateRaw)
	if err != nil {
		return Flight{}, fmt.Errorf("полёт %d: разбор даты %q: %w", flight.ID, dateRaw, err)
	}
	flight.Date = date
	flight.Duration = time.Duration(durationS * float64(time.Second))

	return flight, nil
}
