package auth

import (
	"errors"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// SessionCookieName es el nombre de la cookie que contiene el JWT de sesión.
const SessionCookieName = "vh_session"

// ErrInvalidSessionToken indica que el token de sesión no es válido: firma
// incorrecta, caducado, algoritmo no permitido o sin usuario asociado.
var ErrInvalidSessionToken = errors.New("sesión no válida")

// SessionClaims son los datos que se guardan en el JWT de sesión.
type SessionClaims struct {
	UserID int64 `json:"uid"`
	jwt.RegisteredClaims
}

// NewSessionToken firma un JWT HS256 para el usuario indicado.
func NewSessionToken(secret string, ttl time.Duration, userID int64) (string, error) {
	now := time.Now()

	claims := SessionClaims{
		UserID: userID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.FormatInt(userID, 10),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}

	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).
		SignedString([]byte(secret))
}

// ParseSessionToken valida el token de sesión y devuelve el identificador del
// usuario. Sólo acepta HS256 y exige que el token incluya fecha de caducidad.
func ParseSessionToken(secret, rawToken string) (int64, error) {
	claims := &SessionClaims{}
	token, err := jwt.ParseWithClaims(
		rawToken,
		claims,
		func(*jwt.Token) (any, error) { return []byte(secret), nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
	)
	if err != nil || !token.Valid || claims.UserID <= 0 {
		return 0, ErrInvalidSessionToken
	}

	return claims.UserID, nil
}
