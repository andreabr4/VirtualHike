package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/andreabr4/VirtualHike/backend/internal/model"
	"github.com/jackc/pgx/v5"
)

func (s *RouteStore) GetRouteSummary(ctx context.Context, id int64) (model.Route, error) {
	const query = `
SELECT id, name, continent, COALESCE(description, ''), total_distance_km
FROM routes
WHERE id = $1`

	var route model.Route
	err := s.db.QueryRow(ctx, query, id).Scan(
		&route.ID,
		&route.Name,
		&route.Continent,
		&route.Description,
		&route.TotalDistanceKm,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Route{}, model.ErrRouteNotFound
	}
	if err != nil {
		return model.Route{}, fmt.Errorf("buscar ruta: %w", err)
	}

	return route, nil
}

// GetCurrentUserRoute devuelve la ruta activa y, si no hay ninguna, la última
// completada. Así el progreso puede seguir mostrándose al terminar el reto.
func (s *RouteStore) GetCurrentUserRoute(
	ctx context.Context,
	userID int64,
) (*model.UserRoute, error) {
	const query = `
SELECT id, user_id, route_id, status, distance_walked_km,
       started_at, completed_at, last_sync_at
FROM user_routes
WHERE user_id = $1
ORDER BY (status = 'IN_PROGRESS') DESC, COALESCE(completed_at, started_at) DESC, id DESC
LIMIT 1`

	userRoute, err := scanUserRoute(s.db.QueryRow(ctx, query, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscar ruta actual: %w", err)
	}

	return &userRoute, nil
}

// SaveRouteProgress guarda la actividad diaria y recalcula la distancia total
// de la ruta a partir de la suma de sus días. El LEAST impide que la distancia
// supere la longitud del recorrido y el estado pasa a COMPLETED al llegar.
func (s *RouteStore) SaveRouteProgress(
	ctx context.Context,
	userRouteID int64,
	days []model.DailyActivity,
) (model.UserRoute, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return model.UserRoute{}, fmt.Errorf("iniciar transacción de progreso: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, day := range days {
		const query = `
INSERT INTO daily_activity (user_route_id, activity_date, steps, distance_km)
VALUES ($1, $2::date, $3, $4)
ON CONFLICT (user_route_id, activity_date) DO UPDATE
    SET steps = EXCLUDED.steps,
        distance_km = EXCLUDED.distance_km`

		if _, err := tx.Exec(ctx, query, userRouteID, day.Date, day.Steps, day.DistanceKm); err != nil {
			return model.UserRoute{}, fmt.Errorf("guardar actividad del %s: %w", day.Date, err)
		}
	}

	const update = `
WITH totals AS (
    SELECT COALESCE(SUM(distance_km), 0) AS walked
    FROM daily_activity
    WHERE user_route_id = $1
)
UPDATE user_routes ur
SET distance_walked_km = LEAST(r.total_distance_km, totals.walked),
    status = CASE
        WHEN totals.walked >= r.total_distance_km THEN 'COMPLETED'
        ELSE ur.status
    END,
    completed_at = CASE
        WHEN totals.walked >= r.total_distance_km THEN COALESCE(ur.completed_at, NOW())
        ELSE ur.completed_at
    END,
    last_sync_at = NOW()
FROM routes r, totals
WHERE ur.id = $1 AND r.id = ur.route_id
RETURNING ur.id, ur.user_id, ur.route_id, ur.status, ur.distance_walked_km,
          ur.started_at, ur.completed_at, ur.last_sync_at`

	userRoute, err := scanUserRoute(tx.QueryRow(ctx, update, userRouteID))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.UserRoute{}, model.ErrRouteNotFound
	}
	if err != nil {
		return model.UserRoute{}, fmt.Errorf("recalcular progreso: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return model.UserRoute{}, fmt.Errorf("confirmar progreso: %w", err)
	}

	return userRoute, nil
}

func (s *RouteStore) ListDailyActivity(
	ctx context.Context,
	userRouteID int64,
) ([]model.DailyActivity, error) {
	const query = `
SELECT to_char(activity_date, 'YYYY-MM-DD'), steps, distance_km
FROM daily_activity
WHERE user_route_id = $1
ORDER BY activity_date`

	rows, err := s.db.Query(ctx, query, userRouteID)
	if err != nil {
		return nil, fmt.Errorf("listar actividad diaria: %w", err)
	}
	defer rows.Close()

	days := make([]model.DailyActivity, 0)
	for rows.Next() {
		var day model.DailyActivity
		if err := rows.Scan(&day.Date, &day.Steps, &day.DistanceKm); err != nil {
			return nil, fmt.Errorf("leer actividad diaria: %w", err)
		}
		days = append(days, day)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar actividad diaria: %w", err)
	}

	return days, nil
}
