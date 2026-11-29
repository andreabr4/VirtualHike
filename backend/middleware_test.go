package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
)

// fakeUserStore sustituye a PostgreSQL en los tests del middleware.
type fakeUserStore struct {
	users map[int64]User
	err   error
}

func (f *fakeUserStore) GetUserByID(_ context.Context, id int64) (User, error) {
	if f.err != nil {
		return User{}, f.err
	}

	user, ok := f.users[id]
	if !ok {
		return User{}, pgx.ErrNoRows
	}
	return user, nil
}

func newFakeUserStore() *fakeUserStore {
	return &fakeUserStore{
		users: map[int64]User{
			42: {
				ID:        42,
				Email:     "hiker@example.com",
				Name:      "Hiker",
				AvatarURL: "https://example.com/avatar.png",
			},
		},
	}
}

func signedToken(t *testing.T, app *App, claims sessionClaims) string {
	t.Helper()

	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).
		SignedString([]byte(app.cfg.SessionSecret))
	if err != nil {
		t.Fatalf("no se pudo firmar el token: %v", err)
	}
	return token
}

func requestWithToken(router http.Handler, path, token string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	}
	router.ServeHTTP(w, req)
	return w
}

func TestRequireAuthRejectsInvalidTokens(t *testing.T) {
	app := newTestApp()
	router := gin.New()
	router.GET("/private", app.requireAuth(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	validExpiry := jwt.NewNumericDate(time.Now().Add(time.Hour))

	expiredApp := newTestApp()
	expiredApp.cfg.SessionTTL = -time.Hour
	expiredToken, err := expiredApp.newSessionToken(42)
	if err != nil {
		t.Fatalf("no se pudo firmar el token caducado: %v", err)
	}

	otherApp := newTestApp()
	otherApp.cfg.SessionSecret = "otro-secreto"
	otherSecretToken, err := otherApp.newSessionToken(42)
	if err != nil {
		t.Fatalf("no se pudo firmar el token con otro secreto: %v", err)
	}

	hs512Token, err := jwt.NewWithClaims(jwt.SigningMethodHS512, sessionClaims{
		UserID:           42,
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: validExpiry},
	}).SignedString([]byte(app.cfg.SessionSecret))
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
			token: signedToken(t, app, sessionClaims{UserID: 42}),
		},
		{
			name: "token sin usuario",
			token: signedToken(t, app, sessionClaims{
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
	t.Run("cuenta eliminada devuelve 401", func(t *testing.T) {
		app := newTestApp()
		app.users = &fakeUserStore{users: map[int64]User{}}

		router := gin.New()
		router.GET("/private", app.requireAuth(), func(c *gin.Context) {
			c.Status(http.StatusOK)
		})

		token, err := app.newSessionToken(42)
		if err != nil {
			t.Fatalf("no se pudo firmar el token: %v", err)
		}

		w := requestWithToken(router, "/private", token)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusUnauthorized, w.Code)
		}
	})

	t.Run("error de base de datos devuelve 500", func(t *testing.T) {
		app := newTestApp()
		app.users = &fakeUserStore{err: errors.New("base de datos no disponible")}

		router := gin.New()
		router.GET("/private", app.requireAuth(), func(c *gin.Context) {
			c.Status(http.StatusOK)
		})

		token, err := app.newSessionToken(42)
		if err != nil {
			t.Fatalf("no se pudo firmar el token: %v", err)
		}

		w := requestWithToken(router, "/private", token)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusInternalServerError, w.Code)
		}
	})

	t.Run("cuenta válida deja el usuario en el contexto", func(t *testing.T) {
		app := newTestApp()
		router := gin.New()
		router.GET("/private", app.requireAuth(), func(c *gin.Context) {
			user, ok := currentUser(c)
			if !ok {
				t.Error("el usuario no está en el contexto")
			}
			c.JSON(http.StatusOK, gin.H{
				"userID": c.GetInt64(contextUserIDKey),
				"user":   user,
			})
		})

		token, err := app.newSessionToken(42)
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
	app := newTestApp()
	middleware := RequireAuth(app.cfg.SessionSecret, app.users.GetUserByID)

	router := gin.New()
	router.GET("/one", middleware, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"route": "one"})
	})
	router.GET("/two", middleware, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"route": "two"})
	})

	token, err := app.newSessionToken(42)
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

func TestVerifySessionEndpoint(t *testing.T) {
	app := newTestApp()
	router := gin.New()
	router.GET("/api/auth/verify", app.requireAuth(), app.handleVerifySession)

	t.Run("sin sesión devuelve 401", func(t *testing.T) {
		w := requestWithToken(router, "/api/auth/verify", "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusUnauthorized, w.Code)
		}
	})

	t.Run("sesión válida devuelve la cuenta", func(t *testing.T) {
		token, err := app.newSessionToken(42)
		if err != nil {
			t.Fatalf("no se pudo firmar el token: %v", err)
		}

		w := requestWithToken(router, "/api/auth/verify", token)
		if w.Code != http.StatusOK {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusOK, w.Code)
		}

		var body struct {
			Authenticated bool `json:"authenticated"`
			User          User `json:"user"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("JSON inválido: %v", err)
		}
		if !body.Authenticated {
			t.Error("authenticated debería ser true")
		}
		if body.User.ID != 42 || body.User.Email != "hiker@example.com" {
			t.Fatalf("usuario inesperado: %+v", body.User)
		}
	})

	t.Run("token inválido devuelve 401", func(t *testing.T) {
		w := requestWithToken(router, "/api/auth/verify", "token-invalido")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusUnauthorized, w.Code)
		}
	})
}

func TestMeEndpointUsesAuthenticatedUser(t *testing.T) {
	app := newTestApp()
	router := gin.New()
	router.GET("/api/auth/me", app.requireAuth(), app.handleMe)

	token, err := app.newSessionToken(42)
	if err != nil {
		t.Fatalf("no se pudo firmar el token: %v", err)
	}

	w := requestWithToken(router, "/api/auth/me", token)
	if w.Code != http.StatusOK {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusOK, w.Code)
	}
	if !strings.Contains(w.Body.String(), "hiker@example.com") {
		t.Fatalf("respuesta inesperada: %s", w.Body.String())
	}
}
