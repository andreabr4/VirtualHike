package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/andreabr4/VirtualHike/backend/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"
)

// UserStore implementa las operaciones de usuarios y tokens sobre PostgreSQL.
type UserStore struct {
	db *pgxpool.Pool
}

// NewUserStore crea un almacén de usuarios respaldado por el pool indicado.
func NewUserStore(db *pgxpool.Pool) *UserStore {
	return &UserStore{db: db}
}

// UpsertUser crea el usuario la primera vez que inicia sesión y, en las
// siguientes, actualiza los datos de perfil que devuelve Google.
func (s *UserStore) UpsertUser(
	ctx context.Context,
	googleID, email, name, avatarURL string,
) (model.User, error) {
	const query = `
INSERT INTO users (google_id, email, name, avatar_url)
VALUES ($1, $2, $3, $4)
ON CONFLICT (google_id) DO UPDATE
    SET email      = EXCLUDED.email,
        name       = EXCLUDED.name,
        avatar_url = EXCLUDED.avatar_url
RETURNING id, google_id, COALESCE(email, ''), COALESCE(name, ''), COALESCE(avatar_url, '')`

	var u model.User
	err := s.db.QueryRow(ctx, query, googleID, email, name, avatarURL).
		Scan(&u.ID, &u.GoogleID, &u.Email, &u.Name, &u.AvatarURL)
	if err != nil {
		return model.User{}, fmt.Errorf("guardar usuario: %w", err)
	}

	return u, nil
}

// GetUserByID busca un usuario por su identificador. Si no existe devuelve
// model.ErrUserNotFound para no exponer el driver de base de datos.
func (s *UserStore) GetUserByID(ctx context.Context, id int64) (model.User, error) {
	const query = `
SELECT id, google_id, COALESCE(email, ''), COALESCE(name, ''), COALESCE(avatar_url, ''),
       COALESCE(google_access_token, ''), COALESCE(google_refresh_token, ''), google_token_expiry
FROM users
WHERE id = $1`

	var u model.User
	err := s.db.QueryRow(ctx, query, id).
		Scan(&u.ID, &u.GoogleID, &u.Email, &u.Name, &u.AvatarURL,
			&u.GoogleAccessToken, &u.GoogleRefreshToken, &u.GoogleTokenExpiry)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.User{}, model.ErrUserNotFound
	}
	if err != nil {
		return model.User{}, fmt.Errorf("buscar usuario: %w", err)
	}

	return u, nil
}

// SaveGoogleToken guarda los tokens de Google Health asociados a una cuenta.
func (s *UserStore) SaveGoogleToken(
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
