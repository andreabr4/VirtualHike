package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"
)

// User representa a un usuario autenticado mediante Google OAuth.
type User struct {
	ID        int64  `json:"id"`
	GoogleID  string `json:"-"`
	Email     string `json:"email"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatarUrl"`

	// Tokens de Google Health. Nunca se serializan en las respuestas HTTP;
	// sólo los usa el backend para consultar la API en nombre del usuario.
	GoogleAccessToken  string     `json:"-"`
	GoogleRefreshToken string     `json:"-"`
	GoogleTokenExpiry  *time.Time `json:"-"`
}

func connectDB(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("crear pool de conexiones: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("conectar con PostgreSQL: %w", err)
	}

	return pool, nil
}

// migrate aplica de forma idempotente los cambios necesarios sobre el
// esquema. Es necesario porque los scripts de db/init/ solo se ejecutan la
// primera vez que se crea el volumen de datos.
func migrate(ctx context.Context, pool *pgxpool.Pool) error {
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

// upsertUser crea el usuario la primera vez que inicia sesión y, en las
// siguientes, actualiza los datos de perfil que devuelve Google.
func (a *App) upsertUser(ctx context.Context, googleID, email, name, avatarURL string) (User, error) {
	const query = `
INSERT INTO users (google_id, email, name, avatar_url)
VALUES ($1, $2, $3, $4)
ON CONFLICT (google_id) DO UPDATE
    SET email      = EXCLUDED.email,
        name       = EXCLUDED.name,
        avatar_url = EXCLUDED.avatar_url
RETURNING id, google_id, COALESCE(email, ''), COALESCE(name, ''), COALESCE(avatar_url, '')`

	var u User
	err := a.db.QueryRow(ctx, query, googleID, email, name, avatarURL).
		Scan(&u.ID, &u.GoogleID, &u.Email, &u.Name, &u.AvatarURL)
	if err != nil {
		return User{}, fmt.Errorf("guardar usuario: %w", err)
	}

	return u, nil
}

// UserStore define las operaciones de lectura de usuarios que necesita el
// middleware de autenticación. Permite sustituirlo por un doble de prueba.
type UserStore interface {
	GetUserByID(ctx context.Context, id int64) (User, error)
}

// pgUserStore implementa UserStore sobre PostgreSQL.
type pgUserStore struct {
	db *pgxpool.Pool
}

func (s pgUserStore) GetUserByID(ctx context.Context, id int64) (User, error) {
	const query = `
SELECT id, google_id, COALESCE(email, ''), COALESCE(name, ''), COALESCE(avatar_url, ''),
       COALESCE(google_access_token, ''), COALESCE(google_refresh_token, ''), google_token_expiry
FROM users
WHERE id = $1`

	var u User
	err := s.db.QueryRow(ctx, query, id).
		Scan(&u.ID, &u.GoogleID, &u.Email, &u.Name, &u.AvatarURL,
			&u.GoogleAccessToken, &u.GoogleRefreshToken, &u.GoogleTokenExpiry)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, err
	}
	if err != nil {
		return User{}, fmt.Errorf("buscar usuario: %w", err)
	}

	return u, nil
}

// TokenStore guarda los tokens de Google Health asociados a una cuenta. Se
// separa de UserStore para poder sustituirlo por un doble en los tests.
type TokenStore interface {
	SaveGoogleToken(ctx context.Context, userID int64, token *oauth2.Token) error
}

// pgTokenStore implementa TokenStore sobre PostgreSQL.
type pgTokenStore struct {
	db *pgxpool.Pool
}

func (s pgTokenStore) SaveGoogleToken(
	ctx context.Context,
	userID int64,
	token *oauth2.Token,
) error {
	// Google sólo devuelve refresh_token la primera vez (o al forzar el
	// consentimiento). Si no viene, se conserva el que ya tuviéramos.
	const query = `
UPDATE users
SET google_access_token = $2,
    google_refresh_token = COALESCE(NULLIF($3, ''), google_refresh_token),
    google_token_expiry = $4
WHERE id = $1`

	var expiry *time.Time
	if !token.Expiry.IsZero() {
		expiry = &token.Expiry
	}

	if _, err := s.db.Exec(ctx, query, userID, token.AccessToken, token.RefreshToken, expiry); err != nil {
		return fmt.Errorf("guardar tokens de Google Health: %w", err)
	}

	return nil
}
