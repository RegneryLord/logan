// Package metrics считает сводные показатели полёта по записям телеметрии.
package metrics

import (
	"errors"
	"time"

	"logan/internal/parser"
)

// ErrNoRecords возвращается, когда считать метрики не по чему.
var ErrNoRecords = errors.New("нет записей для расчёта метрик")

// Summary — сводка по полёту.
type Summary struct {
	// Records — число записей, по которым построена сводка.
	Records int
	// Start — самая ранняя метка времени в логе.
	Start time.Time
	// End — самая поздняя метка времени в логе.
	End time.Time
	// Duration — время между Start и End.
	Duration time.Duration
	// MaxAltitude — максимальная высота.
	MaxAltitude float64
	// MaxSpeed — максимальная скорость.
	MaxSpeed float64
	// MinVoltage — минимальное напряжение.
	MinVoltage float64
	// AvgSpeed — средняя арифметическая скорость.
	AvgSpeed float64
	// MaxTemperature — максимальная температура, °C (0 — данных не было).
	MaxTemperature float64
	// MaxAngularRate — максимальная скорость изменения крена/тангажа, °/с.
	MaxAngularRate float64
	// MaxOverload — максимальная перегрузка, g.
	MaxOverload float64
	// Samples — точки графика высоты (не более maxChartSamples).
	Samples []Sample
	// Anomalies — найденные детектором проблемы.
	Anomalies []Anomaly
}

// Calculate строит сводку по записям. Порядок записей не важен:
// длительность считается как разница между крайними метками времени.
// Для пустого среза возвращается ErrNoRecords.
func Calculate(records []parser.Record) (Summary, error) {
	if len(records) == 0 {
		return Summary{}, ErrNoRecords
	}

	first := records[0]
	summary := Summary{
		Records:     len(records),
		MaxAltitude: first.Altitude,
		MaxSpeed:    first.Speed,
		MinVoltage:  first.Voltage,
	}

	earliest, latest := first.Time, first.Time
	var speedSum float64

	for _, rec := range records {
		if rec.Altitude > summary.MaxAltitude {
			summary.MaxAltitude = rec.Altitude
		}
		if rec.Speed > summary.MaxSpeed {
			summary.MaxSpeed = rec.Speed
		}
		if rec.Voltage < summary.MinVoltage {
			summary.MinVoltage = rec.Voltage
		}
		speedSum += rec.Speed

		if rec.Time.Before(earliest) {
			earliest = rec.Time
		}
		if rec.Time.After(latest) {
			latest = rec.Time
		}
	}

	summary.Start = earliest
	summary.End = latest
	summary.Duration = latest.Sub(earliest)
	summary.AvgSpeed = speedSum / float64(len(records))
	summary.Samples = buildCSVSamples(records, earliest)
	summary.Anomalies = DetectAnomalies(summary)

	return summary, nil
}
