package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/andreabr4/VirtualHike/backend/internal/auth"
	"github.com/andreabr4/VirtualHike/backend/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

const testSessionSecret = "test-session-secret"

// fakeUserLookup sustituye a PostgreSQL en los tests del middleware.
type fakeUserLookup struct {
	users map[int64]model.User
	err   error
}

func (f *fakeUserLookup) GetUserByID(_ context.Context, id int64) (model.User, error) {
	if f.err != nil {
		return model.User{}, f.err
	}

	user, ok := f.users[id]
	if !ok {
		return model.User{}, model.ErrUserNotFound
	}
	return user, nil
}

func newFakeUserLookup() *fakeUserLookup {
	return &fakeUserLookup{
		users: map[int64]model.User{
			42: {
				ID:        42,
				Email:     "hiker@example.com",
				Name:      "Hiker",
				AvatarURL: "https://example.com/avatar.png",
			},
		},
	}
}

func signedToken(t *testing.T, claims auth.SessionClaims) string {
	t.Helper()

	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).
		SignedString([]byte(testSessionSecret))
	if err != nil {
		t.Fatalf("no se pudo firmar el token: %v", err)
	}
	return token
}

func requestWithToken(router http.Handler, path, token string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
	}
	router.ServeHTTP(w, req)
	return w
}

func TestRequireAuthRejectsInvalidTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)

	users := newFakeUserLookup()
	guard := RequireAuth(testSessionSecret, users.GetUserByID)
	router := gin.New()
	router.GET("/private", guard, func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	validExpiry := jwt.NewNumericDate(time.Now().Add(time.Hour))

	expiredToken, err := auth.NewSessionToken(testSessionSecret, -time.Hour, 42)
	if err != nil {
		t.Fatalf("no se pudo firmar el token caducado: %v", err)
	}

	otherSecretToken, err := auth.NewSessionToken("otro-secreto", time.Hour, 42)
	if err != nil {
		t.Fatalf("no se pudo firmar el token con otro secreto: %v", err)
	}

	hs512Token, err := jwt.NewWithClaims(jwt.SigningMethodHS512, auth.SessionClaims{
		UserID:           42,
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: validExpiry},
	}).SignedString([]byte(testSessionSecret))
	if err != nil {
		t.Fatalf("no se pudo firmar el token HS512: %v", err)
	}

	tests := []struct {
		name  string
		token string
	}{
		{name: "token manipulado", token: "esto-no-es-un-jwt"},
		{name: "token caducado", token: expiredToken},
		{name: "token firmado con otro secreto", token: otherSecretToken},
		{name: "algoritmo no permitido", token: hs512Token},
		{
			name:  "token sin fecha de caducidad",
			token: signedToken(t, auth.SessionClaims{UserID: 42}),
		},
		{
			name: "token sin usuario",
			token: signedToken(t, auth.SessionClaims{
				RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: validExpiry},
			}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := requestWithToken(router, "/private", tt.token)

			if w.Code != http.StatusUnauthorized {
				t.Fatalf("código esperado %d, obtenido %d", http.StatusUnauthorized, w.Code)
			}
			if !strings.Contains(w.Body.String(), "Sesión no válida.") {
				t.Fatalf("cuerpo inesperado: %s", w.Body.String())
			}
		})
	}
}

func TestRequireAuthChecksAccountExists(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("cuenta eliminada devuelve 401", func(t *testing.T) {
		users := &fakeUserLookup{users: map[int64]model.User{}}
		router := gin.New()
		router.GET("/private", RequireAuth(testSessionSecret, users.GetUserByID), func(c *gin.Context) {
			c.Status(http.StatusOK)
		})

		token, err := auth.NewSessionToken(testSessionSecret, time.Hour, 42)
		if err != nil {
			t.Fatalf("no se pudo firmar el token: %v", err)
		}

		w := requestWithToken(router, "/private", token)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusUnauthorized, w.Code)
		}
	})

	t.Run("error de base de datos devuelve 500", func(t *testing.T) {
		users := &fakeUserLookup{err: errors.New("base de datos no disponible")}
		router := gin.New()
		router.GET("/private", RequireAuth(testSessionSecret, users.GetUserByID), func(c *gin.Context) {
			c.Status(http.StatusOK)
		})

		token, err := auth.NewSessionToken(testSessionSecret, time.Hour, 42)
		if err != nil {
			t.Fatalf("no se pudo firmar el token: %v", err)
		}

		w := requestWithToken(router, "/private", token)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusInternalServerError, w.Code)
		}
	})

	t.Run("cuenta válida deja el usuario en el contexto", func(t *testing.T) {
		users := newFakeUserLookup()
		router := gin.New()
		router.GET("/private", RequireAuth(testSessionSecret, users.GetUserByID), func(c *gin.Context) {
			user, ok := CurrentUser(c)
			if !ok {
				t.Error("el usuario no está en el contexto")
			}
			c.JSON(http.StatusOK, gin.H{
				"userID": c.GetInt64(ContextUserIDKey),
				"user":   user,
			})
		})

		token, err := auth.NewSessionToken(testSessionSecret, time.Hour, 42)
		if err != nil {
			t.Fatalf("no se pudo firmar el token: %v", err)
		}

		w := requestWithToken(router, "/private", token)
		if w.Code != http.StatusOK {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusOK, w.Code)
		}
		if !strings.Contains(w.Body.String(), `"userID":42`) {
			t.Fatalf("respuesta inesperada: %s", w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "hiker@example.com") {
			t.Fatalf("respuesta inesperada: %s", w.Body.String())
		}
	})
}

func TestRequireAuthIsReusable(t *testing.T) {
	gin.SetMode(gin.TestMode)

	users := newFakeUserLookup()
	guard := RequireAuth(testSessionSecret, users.GetUserByID)

	router := gin.New()
	router.GET("/one", guard, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"route": "one"})
	})
	router.GET("/two", guard, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"route": "two"})
	})

	token, err := auth.NewSessionToken(testSessionSecret, time.Hour, 42)
	if err != nil {
		t.Fatalf("no se pudo firmar el token: %v", err)
	}

	for _, path := range []string{"/one", "/two"} {
		w := requestWithToken(router, path, token)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: código esperado %d, obtenido %d", path, http.StatusOK, w.Code)
		}
	}
}
