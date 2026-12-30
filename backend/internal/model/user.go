package model

import (
	"errors"
	"time"
)

// ErrUserNotFound indica que no existe un usuario con el identificador
// solicitado.
var ErrUserNotFound = errors.New("el usuario no existe")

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
