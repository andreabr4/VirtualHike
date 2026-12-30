package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Migrate aplica de forma idempotente los cambios necesarios sobre el
// esquema. Es necesario porque los scripts de db/init/ solo se ejecutan la
// primera vez que se crea el volumen de datos.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	const createUsers = `
CREATE TABLE IF NOT EXISTS users (
    id SERIAL PRIMARY KEY,
    google_id VARCHAR(255) UNIQUE NOT NULL,
    email VARCHAR(255),
    name VARCHAR(255),
    avatar_url TEXT,
    google_access_token TEXT,
    google_refresh_token TEXT,
    google_token_expiry TIMESTAMP WITH TIME ZONE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
)`

	if _, err := pool.Exec(ctx, createUsers); err != nil {
		return fmt.Errorf("crear tabla users: %w", err)
	}

	const addProfileColumns = `
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS email VARCHAR(255),
    ADD COLUMN IF NOT EXISTS name VARCHAR(255),
    ADD COLUMN IF NOT EXISTS avatar_url TEXT,
    ADD COLUMN IF NOT EXISTS google_access_token TEXT,
    ADD COLUMN IF NOT EXISTS google_refresh_token TEXT,
    ADD COLUMN IF NOT EXISTS google_token_expiry TIMESTAMP WITH TIME ZONE`

	if _, err := pool.Exec(ctx, addProfileColumns); err != nil {
		return fmt.Errorf("añadir columnas de perfil y tokens a users: %w", err)
	}

	const createRoutes = `
CREATE TABLE IF NOT EXISTS routes (
    id SERIAL PRIMARY KEY,
    name VARCHAR(150) NOT NULL,
    continent VARCHAR(50) UNIQUE NOT NULL,
    description TEXT,
    total_distance_km NUMERIC(8, 2) NOT NULL CHECK (total_distance_km > 0),
    path_geojson JSONB NOT NULL
)`

	if _, err := pool.Exec(ctx, createRoutes); err != nil {
		return fmt.Errorf("crear tabla routes: %w", err)
	}

	const createUserRoutes = `
CREATE TABLE IF NOT EXISTS user_routes (
    id SERIAL PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    route_id INTEGER NOT NULL REFERENCES routes(id) ON DELETE RESTRICT,
    status VARCHAR(20) NOT NULL DEFAULT 'IN_PROGRESS'
        CHECK (status IN ('IN_PROGRESS', 'COMPLETED')),
    distance_walked_km NUMERIC(8, 2) NOT NULL DEFAULT 0.00 CHECK (distance_walked_km >= 0),
    started_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    completed_at TIMESTAMP WITH TIME ZONE,
    last_sync_at TIMESTAMP WITH TIME ZONE
)`

	if _, err := pool.Exec(ctx, createUserRoutes); err != nil {
		return fmt.Errorf("crear tabla user_routes: %w", err)
	}

	const createActiveRouteIndex = `
CREATE UNIQUE INDEX IF NOT EXISTS idx_one_active_route_per_user
ON user_routes (user_id)
WHERE status = 'IN_PROGRESS'`

	if _, err := pool.Exec(ctx, createActiveRouteIndex); err != nil {
		return fmt.Errorf("crear índice de ruta activa: %w", err)
	}

	const createDailyActivity = `
CREATE TABLE IF NOT EXISTS daily_activity (
    id SERIAL PRIMARY KEY,
    user_route_id INTEGER NOT NULL REFERENCES user_routes(id) ON DELETE CASCADE,
    activity_date DATE NOT NULL,
    steps INTEGER NOT NULL DEFAULT 0 CHECK (steps >= 0),
    distance_km NUMERIC(8, 2) NOT NULL DEFAULT 0.00 CHECK (distance_km >= 0),
    UNIQUE (user_route_id, activity_date)
)`

	if _, err := pool.Exec(ctx, createDailyActivity); err != nil {
		return fmt.Errorf("crear tabla daily_activity: %w", err)
	}

	return nil
}
