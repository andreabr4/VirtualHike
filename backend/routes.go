package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const routeStatusInProgress = "IN_PROGRESS"

var (
	// errRouteNotFound indica que el identificador no corresponde a ninguna
	// ruta del catálogo.
	errRouteNotFound = errors.New("la ruta no existe")

	// errActiveRouteExists indica que el usuario ya tiene otra ruta en curso:
	// sólo puede haber una a la vez.
	errActiveRouteExists = errors.New("el usuario ya tiene una ruta en curso")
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

// RouteStore define las operaciones de rutas que necesitan los handlers. Se
// separa de PostgreSQL para poder sustituirlo por un doble en los tests.
type RouteStore interface {
	ListRoutes(ctx context.Context) ([]Route, error)
	GetRouteByID(ctx context.Context, id int64) (RouteDetail, error)
	RouteExists(ctx context.Context, id int64) (bool, error)
	GetActiveUserRoute(ctx context.Context, userID int64) (*UserRoute, error)
	StartUserRoute(ctx context.Context, userID, routeID int64) (UserRoute, error)
}

// pgRouteStore implementa RouteStore sobre PostgreSQL.
type pgRouteStore struct {
	db *pgxpool.Pool
}

// scanUserRoute lee las columnas comunes de user_routes en el orden en que las
// devuelven las consultas de este archivo.
func scanUserRoute(row pgx.Row) (UserRoute, error) {
	var userRoute UserRoute
	err := row.Scan(
		&userRoute.ID,
		&userRoute.UserID,
		&userRoute.RouteID,
		&userRoute.Status,
		&userRoute.DistanceWalkedKm,
		&userRoute.StartedAt,
		&userRoute.CompletedAt,
		&userRoute.LastSyncAt,
	)
	return userRoute, err
}

func (s pgRouteStore) ListRoutes(ctx context.Context) ([]Route, error) {
	const query = `
SELECT id, name, continent, COALESCE(description, ''), total_distance_km
FROM routes
ORDER BY continent, name`

	rows, err := s.db.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("listar rutas: %w", err)
	}
	defer rows.Close()

	routes := make([]Route, 0)
	for rows.Next() {
		var route Route
		if err := rows.Scan(
			&route.ID,
			&route.Name,
			&route.Continent,
			&route.Description,
			&route.TotalDistanceKm,
		); err != nil {
			return nil, fmt.Errorf("leer ruta: %w", err)
		}
		routes = append(routes, route)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar rutas: %w", err)
	}

	return routes, nil
}

func (s pgRouteStore) GetRouteByID(ctx context.Context, id int64) (RouteDetail, error) {
	const query = `
SELECT id, name, continent, COALESCE(description, ''), total_distance_km, path_geojson
FROM routes
WHERE id = $1`

	var detail RouteDetail
	err := s.db.QueryRow(ctx, query, id).Scan(
		&detail.ID,
		&detail.Name,
		&detail.Continent,
		&detail.Description,
		&detail.TotalDistanceKm,
		&detail.PathGeoJSON,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return RouteDetail{}, errRouteNotFound
	}
	if err != nil {
		return RouteDetail{}, fmt.Errorf("buscar ruta: %w", err)
	}

	return detail, nil
}

// RouteExists comprueba si hay una ruta con ese identificador sin cargar su
// trazado GeoJSON, que puede ser muy grande.
func (s pgRouteStore) RouteExists(ctx context.Context, id int64) (bool, error) {
	const query = `SELECT EXISTS (SELECT 1 FROM routes WHERE id = $1)`

	var exists bool
	if err := s.db.QueryRow(ctx, query, id).Scan(&exists); err != nil {
		return false, fmt.Errorf("comprobar ruta: %w", err)
	}

	return exists, nil
}

func (s pgRouteStore) GetActiveUserRoute(ctx context.Context, userID int64) (*UserRoute, error) {
	const query = `
SELECT id, user_id, route_id, status, distance_walked_km,
       started_at, completed_at, last_sync_at
FROM user_routes
WHERE user_id = $1 AND status = $2
LIMIT 1`

	userRoute, err := scanUserRoute(s.db.QueryRow(ctx, query, userID, routeStatusInProgress))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscar ruta activa: %w", err)
	}

	return &userRoute, nil
}

func (s pgRouteStore) StartUserRoute(
	ctx context.Context,
	userID int64,
	routeID int64,
) (UserRoute, error) {
	// El INSERT ... SELECT WHERE NOT EXISTS cuenta con el índice parcial
	// idx_one_active_route_per_user como última barrera frente a dos
	// peticiones simultáneas. Si aun así chocan, la violación de unicidad se
	// traduce al mismo error de negocio.
	const query = `
INSERT INTO user_routes (user_id, route_id)
SELECT $1, $2
WHERE NOT EXISTS (
    SELECT 1 FROM user_routes WHERE user_id = $1 AND status = $3
)
RETURNING id, user_id, route_id, status, distance_walked_km,
          started_at, completed_at, last_sync_at`

	userRoute, err := scanUserRoute(
		s.db.QueryRow(ctx, query, userID, routeID, routeStatusInProgress),
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return UserRoute{}, errActiveRouteExists
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505": // unique_violation: ya hay una ruta activa
			return UserRoute{}, errActiveRouteExists
		case "23503": // foreign_key_violation: la ruta ya no existe
			return UserRoute{}, errRouteNotFound
		}
	}
	if err != nil {
		return UserRoute{}, fmt.Errorf("iniciar ruta: %w", err)
	}

	return userRoute, nil
}

// handleListRoutes devuelve el catálogo de rutas disponible.
func (a *App) handleListRoutes(c *gin.Context) {
	routes, err := a.routes.ListRoutes(c.Request.Context())
	if err != nil {
		log.Printf("routes: no se pudieron listar: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudieron obtener las rutas."})
		return
	}

	c.JSON(http.StatusOK, gin.H{"routes": routes})
}

// handleRouteDetail devuelve una ruta con su trazado GeoJSON.
func (a *App) handleRouteDetail(c *gin.Context) {
	id, ok := routeIDParam(c)
	if !ok {
		return
	}

	detail, err := a.routes.GetRouteByID(c.Request.Context(), id)
	if errors.Is(err, errRouteNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "La ruta no existe."})
		return
	}
	if err != nil {
		log.Printf("routes: no se pudo obtener la ruta %d: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo obtener la ruta."})
		return
	}

	c.JSON(http.StatusOK, gin.H{"route": detail})
}

// handleSelectRoute inicia la ruta indicada para el usuario de la sesión. Si
// esa misma ruta ya está en curso la respuesta es idempotente; si tiene otra
// distinta, se rechaza porque sólo puede haber una activa.
func (a *App) handleSelectRoute(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "No autenticado."})
		return
	}

	id, ok := routeIDParam(c)
	if !ok {
		return
	}

	ctx := c.Request.Context()

	exists, err := a.routes.RouteExists(ctx, id)
	if err != nil {
		log.Printf("routes: no se pudo comprobar la ruta %d: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo seleccionar la ruta."})
		return
	}
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "La ruta no existe."})
		return
	}

	active, err := a.routes.GetActiveUserRoute(ctx, user.ID)
	if err != nil {
		log.Printf("routes: no se pudo consultar la ruta activa del usuario %d: %v", user.ID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo seleccionar la ruta."})
		return
	}
	if active != nil {
		if active.RouteID == id {
			c.JSON(http.StatusOK, gin.H{"userRoute": active})
			return
		}
		c.JSON(http.StatusConflict, gin.H{
			"error":         "Ya tienes una ruta en curso. Termínala antes de empezar otra.",
			"activeRouteId": active.RouteID,
		})
		return
	}

	userRoute, err := a.routes.StartUserRoute(ctx, user.ID, id)
	if errors.Is(err, errActiveRouteExists) {
		c.JSON(http.StatusConflict, gin.H{
			"error": "Ya tienes una ruta en curso. Termínala antes de empezar otra.",
		})
		return
	}
	if errors.Is(err, errRouteNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "La ruta no existe."})
		return
	}
	if err != nil {
		log.Printf("routes: no se pudo iniciar la ruta %d del usuario %d: %v", id, user.ID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo seleccionar la ruta."})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"userRoute": userRoute})
}

// routeIDParam valida el identificador de ruta de la URL. Si no es válido
// escribe la respuesta y devuelve false.
func routeIDParam(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "El identificador de la ruta no es válido."})
		return 0, false
	}

	return id, true
}
