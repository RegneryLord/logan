package metrics

import (
	"math"
	"sort"
	"time"

	"logan/internal/parser"
)

// maxChartSamples — сколько точек высоты храним для графика.
const maxChartSamples = 600

// Sample — точка графика высоты: смещение от начала полёта и высота.
type Sample struct {
	Offset   time.Duration
	Altitude float64
}

// altitudePoint — пара «время сообщения, высота» до нормировки.
type altitudePoint struct {
	timestamp uint64
	altitude  float64
}

// buildCSVSamples строит точки высоты из записей CSV.
func buildCSVSamples(records []parser.Record, start time.Time) []Sample {
	if len(records) == 0 {
		return nil
	}

	samples := make([]Sample, 0, len(records))
	for _, rec := range records {
		samples = append(samples, Sample{
			Offset:   rec.Time.Sub(start),
			Altitude: rec.Altitude,
		})
	}

	return downsample(samples)
}

// buildULogSamples переводит точки ULog в смещения от earliest и прореживает.
func buildULogSamples(points []altitudePoint, earliest uint64) []Sample {
	if len(points) == 0 {
		return nil
	}

	samples := make([]Sample, 0, len(points))
	for _, point := range points {
		if point.timestamp < earliest {
			continue
		}
		samples = append(samples, Sample{
			Offset:   time.Duration(point.timestamp-earliest) * time.Microsecond,
			Altitude: point.altitude,
		})
	}

	return downsample(samples)
}

// downsample сортирует точки по времени и равномерно прореживает их,
// сохраняя первую и последнюю точки.
func downsample(samples []Sample) []Sample {
	if len(samples) == 0 {
		return nil
	}

	sort.SliceStable(samples, func(i, j int) bool {
		return samples[i].Offset < samples[j].Offset
	})

	if len(samples) <= maxChartSamples {
		return samples
	}

	step := float64(len(samples)-1) / float64(maxChartSamples-1)
	thinned := make([]Sample, 0, maxChartSamples)
	for i := 0; i < maxChartSamples; i++ {
		index := int(math.Round(float64(i) * step))
		thinned = append(thinned, samples[index])
	}

	return thinned
}
