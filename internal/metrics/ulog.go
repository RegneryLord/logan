package metrics

import (
	"errors"
	"io"
	"math"
	"time"

	"logan/internal/parser"
)

// Имена топиков, из которых берутся метрики ULog.
const (
	topicLocalPosition  = "vehicle_local_position"
	topicGlobalPosition = "vehicle_global_position"
	topicGPS            = "sensor_gps"
	topicBattery        = "battery_status"
)

// ULogSource — поток декодированных сообщений ULog.
type ULogSource interface {
	// Next возвращает следующее сообщение или io.EOF.
	Next() (*parser.DecodedMessage, error)
	// Header возвращает заголовок файла (время начала лога).
	Header() parser.ULogHeader
}

// CalculateULogMetrics проходит по всем декодированным сообщениям
// и считает сводку полёта:
//
//   - высота: -z из vehicle_local_position либо alt из vehicle_global_position;
//   - скорость: |v| из vx/vy/vz vehicle_local_position либо vel_m_s из sensor_gps;
//   - напряжение: минимум voltage_filtered из battery_status;
//   - длительность: разница между крайними timestamp сообщений.
//
// Если данных для какой-то метрики нет, её значение остаётся нулевым.
// Для пустого потока возвращается ErrNoRecords.
func CalculateULogMetrics(source ULogSource) (Summary, error) {
	if source == nil {
		return Summary{}, ErrNoRecords
	}

	var (
		records int

		localAltitude      float64
		haveLocalAltitude  bool
		localAltPoints     []altitudePoint
		globalAltitude     float64
		haveGlobalAltitude bool
		globalAltPoints    []altitudePoint

		localSpeed      float64
		haveLocalSpeed  bool
		gpsSpeed        float64
		haveGPSSpeed    bool
		localSpeedSum   float64
		localSpeedCount int
		gpsSpeedSum     float64
		gpsSpeedCount   int

		minVoltage  float64
		haveVoltage bool

		earliest uint64
		latest   uint64
		haveTime bool
	)

	for {
		msg, err := source.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Summary{}, err
		}
		records++

		ts, hasTimestamp := messageTimestamp(msg)
		if hasTimestamp {
			if !haveTime || ts < earliest {
				earliest = ts
			}
			if !haveTime || ts > latest {
				latest = ts
			}
			haveTime = true
		}

		switch msg.Name {
		case topicLocalPosition:
			if z, ok := floatField(msg, "z"); ok {
				altitude := -z // в NED ось z направлена вниз
				if !haveLocalAltitude || altitude > localAltitude {
					localAltitude = altitude
					haveLocalAltitude = true
				}
				if hasTimestamp {
					localAltPoints = append(localAltPoints, altitudePoint{timestamp: ts, altitude: altitude})
				}
			}

			vx, okX := floatField(msg, "vx")
			vy, okY := floatField(msg, "vy")
			vz, okZ := floatField(msg, "vz")
			if okX && okY && okZ {
				speed := math.Sqrt(vx*vx + vy*vy + vz*vz)
				if !haveLocalSpeed || speed > localSpeed {
					localSpeed = speed
					haveLocalSpeed = true
				}
				localSpeedSum += speed
				localSpeedCount++
			}

		case topicGlobalPosition:
			if alt, ok := floatField(msg, "alt"); ok {
				if !haveGlobalAltitude || alt > globalAltitude {
					globalAltitude = alt
					haveGlobalAltitude = true
				}
				if hasTimestamp {
					globalAltPoints = append(globalAltPoints, altitudePoint{timestamp: ts, altitude: alt})
				}
			}

		case topicGPS:
			if speed, ok := floatField(msg, "vel_m_s"); ok {
				if !haveGPSSpeed || speed > gpsSpeed {
					gpsSpeed = speed
					haveGPSSpeed = true
				}
				gpsSpeedSum += speed
				gpsSpeedCount++
			}

		case topicBattery:
			if voltage, ok := floatField(msg, "voltage_filtered"); ok {
				if !haveVoltage || voltage < minVoltage {
					minVoltage = voltage
					haveVoltage = true
				}
			}
		}
	}

	if records == 0 {
		return Summary{}, ErrNoRecords
	}

	summary := Summary{Records: records}

	switch {
	case haveLocalAltitude:
		summary.MaxAltitude = localAltitude
	case haveGlobalAltitude:
		summary.MaxAltitude = globalAltitude
	}

	switch {
	case haveLocalSpeed:
		summary.MaxSpeed = localSpeed
		summary.AvgSpeed = localSpeedSum / float64(localSpeedCount)
	case haveGPSSpeed:
		summary.MaxSpeed = gpsSpeed
		summary.AvgSpeed = gpsSpeedSum / float64(gpsSpeedCount)
	}

	if haveVoltage {
		summary.MinVoltage = minVoltage
	}

	if haveTime {
		summary.Duration = time.Duration(latest-earliest) * time.Microsecond

		// uORB-timestamp в PX4 отсчитывается от старта системы, поэтому
		// дату полёта берём из заголовка ULog (время начала логирования).
		if header := source.Header(); header.Timestamp != 0 {
			summary.Start = header.Time()
			summary.End = summary.Start.Add(summary.Duration)
		}

		// Для графика берём ту же высоту, что и для максимума:
		// локальная позиция приоритетнее глобальной.
		altPoints := localAltPoints
		if len(altPoints) == 0 {
			altPoints = globalAltPoints
		}
		summary.Samples = buildULogSamples(altPoints, earliest)
	}

	return summary, nil
}

// messageTimestamp возвращает поле timestamp сообщения.
func messageTimestamp(msg *parser.DecodedMessage) (uint64, bool) {
	field, ok := msg.Field("timestamp")
	if !ok {
		return 0, false
	}
	ts, ok := field.Value.(uint64)
	return ts, ok
}

// floatField возвращает конечное значение float-поля.
func floatField(msg *parser.DecodedMessage, name string) (float64, bool) {
	field, ok := msg.Field(name)
	if !ok {
		return 0, false
	}
	value, ok := field.Value.(float64)
	if !ok || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false
	}
	return value, true
}
