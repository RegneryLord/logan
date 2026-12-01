package metrics

import "fmt"

// Пороговые значения детектора аномалий.
const (
	// ThresholdLowVoltage — минимально допустимое напряжение, В.
	ThresholdLowVoltage = 10.5
	// ThresholdOverheat — максимально допустимая температура, °C.
	ThresholdOverheat = 80.0
	// ThresholdAngularRate — максимальная скорость изменения крена/тангажа, °/с.
	ThresholdAngularRate = 300.0
	// ThresholdOverloadG — максимально допустимая перегрузка, g.
	ThresholdOverloadG = 4.0
)

// AnomalyType — машиночитаемый тип аномалии.
type AnomalyType string

// Типы аномалий.
const (
	AnomalyLowVoltage    AnomalyType = "low_voltage"
	AnomalyOverheat      AnomalyType = "overheat"
	AnomalySharpManeuver AnomalyType = "sharp_maneuver"
	AnomalyOverload      AnomalyType = "overload"
)

// Anomaly — найденная проблема полёта.
type Anomaly struct {
	// Type — тип аномалии.
	Type AnomalyType
	// Description — human-readable описание без запятых: список аномалий
	// хранится в БД через запятую.
	Description string
}

// String возвращает описание аномалии.
func (a Anomaly) String() string {
	return a.Description
}

// DetectAnomalies сравнивает сводку с порогами и возвращает найденные
// проблемы в стабильном порядке: напряжение, перегрев, манёвр, перегрузка.
// Нулевые значения означают отсутствие данных и аномалией не считаются.
func DetectAnomalies(s Summary) []Anomaly {
	var anomalies []Anomaly

	if s.MinVoltage > 0 && s.MinVoltage < ThresholdLowVoltage {
		anomalies = append(anomalies, Anomaly{
			Type: AnomalyLowVoltage,
			Description: fmt.Sprintf("Просадка напряжения: %.2f В ниже порога %.1f В",
				s.MinVoltage, ThresholdLowVoltage),
		})
	}

	if s.MaxTemperature > ThresholdOverheat {
		anomalies = append(anomalies, Anomaly{
			Type: AnomalyOverheat,
			Description: fmt.Sprintf("Перегрев: %.1f °C выше порога %.0f °C",
				s.MaxTemperature, ThresholdOverheat),
		})
	}

	if s.MaxAngularRate > ThresholdAngularRate {
		anomalies = append(anomalies, Anomaly{
			Type: AnomalySharpManeuver,
			Description: fmt.Sprintf("Резкий манёвр: %.0f °/с выше порога %.0f °/с",
				s.MaxAngularRate, ThresholdAngularRate),
		})
	}

	if s.MaxOverload > ThresholdOverloadG {
		anomalies = append(anomalies, Anomaly{
			Type: AnomalyOverload,
			Description: fmt.Sprintf("Перегрузка: %.1f g выше порога %.1f g",
				s.MaxOverload, ThresholdOverloadG),
		})
	}

	return anomalies
}
