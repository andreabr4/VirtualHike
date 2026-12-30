package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/andreabr4/VirtualHike/backend/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RouteStore implementa las operaciones de rutas y progreso sobre PostgreSQL.
type RouteStore struct {
	db *pgxpool.Pool
}

// NewRouteStore crea un almacén de rutas respaldado por el pool indicado.
func NewRouteStore(db *pgxpool.Pool) *RouteStore {
	return &RouteStore{db: db}
}

// scanUserRoute lee las columnas comunes de user_routes en el orden en que las
// devuelven las consultas de este archivo.
func scanUserRoute(row pgx.Row) (model.UserRoute, error) {
	var userRoute model.UserRoute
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

func (s *RouteStore) ListRoutes(ctx context.Context) ([]model.Route, error) {
	const query = `
SELECT id, name, continent, COALESCE(description, ''), total_distance_km
FROM routes
ORDER BY continent, name`

	rows, err := s.db.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("listar rutas: %w", err)
	}
	defer rows.Close()

	routes := make([]model.Route, 0)
	for rows.Next() {
		var route model.Route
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

func (s *RouteStore) GetRouteByID(ctx context.Context, id int64) (model.RouteDetail, error) {
	const query = `
SELECT id, name, continent, COALESCE(description, ''), total_distance_km, path_geojson
FROM routes
WHERE id = $1`

	var detail model.RouteDetail
	err := s.db.QueryRow(ctx, query, id).Scan(
		&detail.ID,
		&detail.Name,
		&detail.Continent,
		&detail.Description,
		&detail.TotalDistanceKm,
		&detail.PathGeoJSON,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.RouteDetail{}, model.ErrRouteNotFound
	}
	if err != nil {
		return model.RouteDetail{}, fmt.Errorf("buscar ruta: %w", err)
	}

	return detail, nil
}

// RouteExists comprueba si hay una ruta con ese identificador sin cargar su
// trazado GeoJSON, que puede ser muy grande.
func (s *RouteStore) RouteExists(ctx context.Context, id int64) (bool, error) {
	const query = `SELECT EXISTS (SELECT 1 FROM routes WHERE id = $1)`

	var exists bool
	if err := s.db.QueryRow(ctx, query, id).Scan(&exists); err != nil {
		return false, fmt.Errorf("comprobar ruta: %w", err)
	}

	return exists, nil
}

func (s *RouteStore) GetActiveUserRoute(ctx context.Context, userID int64) (*model.UserRoute, error) {
	const query = `
SELECT id, user_id, route_id, status, distance_walked_km,
       started_at, completed_at, last_sync_at
FROM user_routes
WHERE user_id = $1 AND status = $2
LIMIT 1`

	userRoute, err := scanUserRoute(s.db.QueryRow(ctx, query, userID, model.RouteStatusInProgress))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscar ruta activa: %w", err)
	}

	return &userRoute, nil
}

func (s *RouteStore) StartUserRoute(
	ctx context.Context,
	userID int64,
	routeID int64,
) (model.UserRoute, error) {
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
		s.db.QueryRow(ctx, query, userID, routeID, model.RouteStatusInProgress),
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.UserRoute{}, model.ErrActiveRouteExists
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505": // unique_violation: ya hay una ruta activa
			return model.UserRoute{}, model.ErrActiveRouteExists
		case "23503": // foreign_key_violation: la ruta ya no existe
			return model.UserRoute{}, model.ErrRouteNotFound
		}
	}
	if err != nil {
		return model.UserRoute{}, fmt.Errorf("iniciar ruta: %w", err)
	}

	return userRoute, nil
}
