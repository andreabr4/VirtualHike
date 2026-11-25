package main

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
)

const contextUserKey = "user"

// UserLookup carga la cuenta asociada a una sesión. Permite que el
// middleware compruebe que el usuario sigue existiendo sin acoplarse
// directamente a PostgreSQL.
type UserLookup func(ctx context.Context, userID int64) (User, error)

// RequireAuth devuelve un middleware reutilizable de Gin que exige una
// sesión válida. Además de comprobar la firma, la caducidad y el algoritmo
// del JWT de la cookie, verifica que la cuenta siga existiendo en la base de
// datos; así una cuenta eliminada no puede seguir usando una sesión antigua.
//
// Al pasar la validación deja disponibles en el contexto de Gin el ID del
// usuario (contextUserIDKey) y el propio usuario (contextUserKey).
func RequireAuth(secret string, lookup UserLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		if secret == "" || lookup == nil {
			log.Println("auth: RequireAuth mal configurado (falta el secreto o el UserLookup)")
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "Error interno."})
			return
		}

		rawToken, err := c.Cookie(sessionCookieName)
		if err != nil || rawToken == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "No autenticado."})
			return
		}

		claims := &sessionClaims{}
		token, err := jwt.ParseWithClaims(
			rawToken,
			claims,
			func(*jwt.Token) (any, error) { return []byte(secret), nil },
			jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
			jwt.WithExpirationRequired(),
		)
		if err != nil || !token.Valid || claims.UserID <= 0 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Sesión no válida."})
			return
		}

		user, err := lookup(c.Request.Context(), claims.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Sesión no válida."})
			return
		}
		if err != nil {
			log.Printf("auth: no se pudo comprobar la cuenta %d: %v", claims.UserID, err)
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "Error interno."})
			return
		}

		c.Set(contextUserIDKey, user.ID)
		c.Set(contextUserKey, user)
		c.Next()
	}
}

// currentUser devuelve el usuario que RequireAuth dejó en el contexto.
func currentUser(c *gin.Context) (User, bool) {
	value, exists := c.Get(contextUserKey)
	if !exists {
		return User{}, false
	}

	user, ok := value.(User)
	return user, ok
}
