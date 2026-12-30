package middleware

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/andreabr4/VirtualHike/backend/internal/auth"
	"github.com/andreabr4/VirtualHike/backend/internal/model"
	"github.com/gin-gonic/gin"
)

const (
	// ContextUserIDKey es la clave de Gin donde se guarda el ID del usuario.
	ContextUserIDKey = "userID"

	// ContextUserKey es la clave de Gin donde se guarda el usuario completo.
	ContextUserKey = "user"
)

// UserLookup carga la cuenta asociada a una sesión. Permite que el
// middleware compruebe que el usuario sigue existiendo sin acoplarse
// directamente a PostgreSQL.
type UserLookup func(ctx context.Context, userID int64) (model.User, error)

// RequireAuth devuelve un middleware reutilizable de Gin que exige una
// sesión válida. Además de comprobar la firma, la caducidad y el algoritmo
// del JWT de la cookie, verifica que la cuenta siga existiendo en la base de
// datos; así una cuenta eliminada no puede seguir usando una sesión antigua.
//
// Al pasar la validación deja disponibles en el contexto de Gin el ID del
// usuario (ContextUserIDKey) y el propio usuario (ContextUserKey).
func RequireAuth(secret string, lookup UserLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		if secret == "" || lookup == nil {
			log.Println("auth: RequireAuth mal configurado (falta el secreto o el UserLookup)")
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "Error interno."})
			return
		}

		rawToken, err := c.Cookie(auth.SessionCookieName)
		if err != nil || rawToken == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "No autenticado."})
			return
		}

		userID, err := auth.ParseSessionToken(secret, rawToken)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Sesión no válida."})
			return
		}

		user, err := lookup(c.Request.Context(), userID)
		if errors.Is(err, model.ErrUserNotFound) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Sesión no válida."})
			return
		}
		if err != nil {
			log.Printf("auth: no se pudo comprobar la cuenta %d: %v", userID, err)
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "Error interno."})
			return
		}

		c.Set(ContextUserIDKey, user.ID)
		c.Set(ContextUserKey, user)
		c.Next()
	}
}

// CurrentUser devuelve el usuario que RequireAuth dejó en el contexto.
func CurrentUser(c *gin.Context) (model.User, bool) {
	value, exists := c.Get(ContextUserKey)
	if !exists {
		return model.User{}, false
	}

	user, ok := value.(model.User)
	return user, ok
}
