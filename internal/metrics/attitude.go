package metrics

import "math"

// QuatRollPitch считает крен и тангаж (в градусах) из кватерниона
// wxyz, представленного срезом []any из декодера ULog.
func QuatRollPitch(value any) (roll, pitch float64, ok bool) {
	array, ok := value.([]any)
	if !ok || len(array) < 4 {
		return 0, 0, false
	}

	q := make([]float64, 4)
	for i := 0; i < 4; i++ {
		v, ok := array[i].(float64)
		if !ok {
			return 0, 0, false
		}
		q[i] = v
	}

	w, x, y, z := q[0], q[1], q[2], q[3]
	roll = math.Atan2(2*(w*x+y*z), 1-2*(x*x+y*y))

	sinPitch := 2 * (w*y - z*x)
	if sinPitch > 1 {
		sinPitch = 1
	}
	if sinPitch < -1 {
		sinPitch = -1
	}
	pitch = math.Asin(sinPitch)

	const radToDeg = 180 / math.Pi
	return roll * radToDeg, pitch * radToDeg, true
}

// normalizeAngleDelta приводит разницу углов к диапазону (-180, 180] градусов,
// чтобы переход через ±180° не выглядел резким манёвром.
func normalizeAngleDelta(delta float64) float64 {
	for delta > 180 {
		delta -= 360
	}
	for delta <= -180 {
		delta += 360
	}
	return delta
}
