package model

import (
	"encoding/json"
	"errors"
	"time"
)

const (
	// RouteStatusInProgress indica que el usuario está recorriendo la ruta.
	RouteStatusInProgress = "IN_PROGRESS"

	// RouteStatusCompleted indica que el usuario ha terminado la ruta.
	RouteStatusCompleted = "COMPLETED"
)

var (
	// ErrRouteNotFound indica que el identificador no corresponde a ninguna
	// ruta del catálogo.
	ErrRouteNotFound = errors.New("la ruta no existe")

	// ErrActiveRouteExists indica que el usuario ya tiene otra ruta en curso:
	// sólo puede haber una a la vez.
	ErrActiveRouteExists = errors.New("el usuario ya tiene una ruta en curso")
)

// Route es la información resumida de una ruta del catálogo. No incluye el
// trazado GeoJSON para que el listado sea ligero.
type Route struct {
	ID              int64   `json:"id"`
	Name            string  `json:"name"`
	Continent       string  `json:"continent"`
	Description     string  `json:"description"`
	TotalDistanceKm float64 `json:"totalDistanceKm"`
}

// RouteDetail añade el trazado completo, que sólo se envía al pedir el
// detalle de una ruta concreta.
type RouteDetail struct {
	Route
	PathGeoJSON json.RawMessage `json:"pathGeoJson"`
}

// UserRoute representa la relación entre un usuario y la ruta que está
// recorriendo. El identificador del usuario no se serializa: siempre se
// deduce de la sesión.
type UserRoute struct {
	ID               int64      `json:"id"`
	UserID           int64      `json:"-"`
	RouteID          int64      `json:"routeId"`
	Status           string     `json:"status"`
	DistanceWalkedKm float64    `json:"distanceWalkedKm"`
	StartedAt        time.Time  `json:"startedAt"`
	CompletedAt      *time.Time `json:"completedAt,omitempty"`
	LastSyncAt       *time.Time `json:"lastSyncAt,omitempty"`
}

// DailyActivity es la actividad de un día concreto asociada a una ruta.
type DailyActivity struct {
	Date       string
	Steps      int64
	DistanceKm float64
}
