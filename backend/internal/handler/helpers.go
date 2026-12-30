package handler

import (
	"errors"
	"math"
	"time"
)

// parseTodayParam interpreta el parámetro opcional today (fecha civil del
// navegador) y, si no llega, usa la fecha del servidor.
func parseTodayParam(raw string) (time.Time, error) {
	if raw == "" {
		now := time.Now()
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC), nil
	}

	day, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return time.Time{}, errors.New("el parámetro today debe tener formato YYYY-MM-DD")
	}

	return day, nil
}

func round2(value float64) float64 {
	return math.Round(value*100) / 100
}
