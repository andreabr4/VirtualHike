package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/andreabr4/VirtualHike/backend/internal/middleware"
	"github.com/andreabr4/VirtualHike/backend/internal/model"
	"github.com/gin-gonic/gin"
)

func TestGoogleLoginRedirectsWithStateAndPKCE(t *testing.T) {
	authHandler := newTestAuthHandler(newFakeUserStore(), &fakeTokenStore{})
	router := gin.New()
	router.GET("/api/auth/google/login", authHandler.GoogleLogin)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/auth/google/login", nil)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusTemporaryRedirect {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusTemporaryRedirect, w.Code)
	}

	location, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatalf("Location inválida: %v", err)
	}
	if location.Host != "accounts.google.com" {
		t.Fatalf("host esperado accounts.google.com, obtenido %s", location.Host)
	}

	q := location.Query()
	if q.Get("client_id") != "test-client-id" {
		t.Errorf("client_id inesperado: %q", q.Get("client_id"))
	}
	if q.Get("state") == "" {
		t.Error("falta el parámetro state")
	}
	if q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" {
		t.Error("falta el code_challenge PKCE con método S256")
	}
	if q.Get("access_type") != "offline" {
		t.Errorf("access_type esperado offline, obtenido %q", q.Get("access_type"))
	}
	if !strings.Contains(q.Get("scope"), "googlehealth.activity_and_fitness.readonly") {
		t.Errorf("falta el scope de Google Health: %q", q.Get("scope"))
	}

	cookies := w.Result().Cookies()
	stateCookie := findCookie(cookies, stateCookieName)
	if stateCookie == nil || stateCookie.Value != q.Get("state") {
		t.Error("la cookie de state no coincide con el state enviado a Google")
	}
	if findCookie(cookies, verifierCookieName) == nil {
		t.Error("falta la cookie del verifier PKCE")
	}
}

func TestGoogleLoginForceRequestsConsent(t *testing.T) {
	authHandler := newTestAuthHandler(newFakeUserStore(), &fakeTokenStore{})
	router := gin.New()
	router.GET("/api/auth/google/login", authHandler.GoogleLogin)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/auth/google/login?force=1", nil)
	router.ServeHTTP(w, req)

	location, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatalf("Location inválida: %v", err)
	}
	if got := location.Query().Get("prompt"); got != "consent" {
		t.Errorf("prompt esperado consent, obtenido %q", got)
	}
}

func TestGoogleCallbackRejectsMismatchedState(t *testing.T) {
	authHandler := newTestAuthHandler(newFakeUserStore(), &fakeTokenStore{})
	router := gin.New()
	router.GET("/api/auth/google/callback", authHandler.GoogleCallback)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodGet,
		"/api/auth/google/callback?state=attacker&code=whatever",
		nil,
	)
	req.AddCookie(&http.Cookie{Name: stateCookieName, Value: "legit"})
	router.ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusSeeOther, w.Code)
	}

	location := w.Header().Get("Location")
	if !strings.Contains(location, "auth=error") || !strings.Contains(location, "reason=invalid_state") {
		t.Fatalf("redirección de error inesperada: %s", location)
	}
}

func TestRequireAuth(t *testing.T) {
	users := newFakeUserStore()
	router := gin.New()
	router.GET("/me", newAuthMiddleware(users.GetUserByID), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"userID": c.GetInt64(middleware.ContextUserIDKey)})
	})

	t.Run("sin cookie devuelve 401", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusUnauthorized, w.Code)
		}
	})

	t.Run("token válido devuelve el usuario", func(t *testing.T) {
		token := newSessionToken(t, 42)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		req.AddCookie(sessionCookie(token))
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusOK, w.Code)
		}
		if !strings.Contains(w.Body.String(), "42") {
			t.Fatalf("respuesta inesperada: %s", w.Body.String())
		}
	})

	t.Run("token manipulado devuelve 401", func(t *testing.T) {
		token := newSessionToken(t, 42)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		req.AddCookie(sessionCookie(token + "x"))
		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusUnauthorized, w.Code)
		}
	})
}

func TestVerifySessionEndpoint(t *testing.T) {
	authHandler := newTestAuthHandler(newFakeUserStore(), &fakeTokenStore{})
	users := newFakeUserStore()
	router := gin.New()
	router.GET("/api/auth/verify", newAuthMiddleware(users.GetUserByID), authHandler.VerifySession)

	t.Run("sin sesión devuelve 401", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/auth/verify", nil)
		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusUnauthorized, w.Code)
		}
	})

	t.Run("sesión válida devuelve la cuenta", func(t *testing.T) {
		token := newSessionToken(t, 42)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/auth/verify", nil)
		req.AddCookie(sessionCookie(token))
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusOK, w.Code)
		}

		var body struct {
			Authenticated bool       `json:"authenticated"`
			User          model.User `json:"user"`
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
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/auth/verify", nil)
		req.AddCookie(sessionCookie("token-invalido"))
		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusUnauthorized, w.Code)
		}
	})
}

func TestMeEndpointUsesAuthenticatedUser(t *testing.T) {
	authHandler := newTestAuthHandler(newFakeUserStore(), &fakeTokenStore{})
	users := newFakeUserStore()
	router := gin.New()
	router.GET("/api/auth/me", newAuthMiddleware(users.GetUserByID), authHandler.Me)

	token := newSessionToken(t, 42)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	req.AddCookie(sessionCookie(token))
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusOK, w.Code)
	}
	if !strings.Contains(w.Body.String(), "hiker@example.com") {
		t.Fatalf("respuesta inesperada: %s", w.Body.String())
	}
}
