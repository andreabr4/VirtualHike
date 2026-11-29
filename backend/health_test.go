package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
)

type fakeTokenStore struct {
	saved []*oauth2.Token
}

func (f *fakeTokenStore) SaveGoogleToken(_ context.Context, _ int64, token *oauth2.Token) error {
	f.saved = append(f.saved, token)
	return nil
}

func newHealthTestApp(t *testing.T, serverURL string, user User) (*App, *gin.Engine) {
	t.Helper()

	app := newTestApp()
	app.cfg.HealthAPIBaseURL = serverURL
	app.tokens = &fakeTokenStore{}
	app.users = &fakeUserStore{users: map[int64]User{42: user}}

	router := gin.New()
	router.GET("/api/health/summary", app.requireAuth(), app.handleHealthSummary)

	return app, router
}

func callHealthSummary(t *testing.T, app *App, router http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()

	token, err := app.newSessionToken(42)
	if err != nil {
		t.Fatalf("no se pudo firmar el token: %v", err)
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	router.ServeHTTP(w, req)

	return w
}

func decodeHealthSummary(t *testing.T, w *httptest.ResponseRecorder) healthSummary {
	t.Helper()

	var summary healthSummary
	if err := json.Unmarshal(w.Body.Bytes(), &summary); err != nil {
		t.Fatalf("JSON inválido (%s): %v", w.Body.String(), err)
	}
	return summary
}

func TestHealthSummaryWithoutTokenRequiresReauth(t *testing.T) {
	app, router := newHealthTestApp(t, "http://unused", User{ID: 42})

	w := callHealthSummary(t, app, router, "/api/health/summary")

	if w.Code != http.StatusOK {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusOK, w.Code)
	}

	summary := decodeHealthSummary(t, w)
	if summary.Available {
		t.Error("available debería ser false")
	}
	if summary.Reason != "reauth_required" {
		t.Fatalf("reason inesperado: %q", summary.Reason)
	}
}

func TestHealthSummaryAccountNotLinked(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users/me/identity" {
			t.Errorf("ruta inesperada: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{
			"error": {
				"code": 400,
				"message": "The account is not linked to Google Health.",
				"status": "FAILED_PRECONDITION",
				"details": [{
					"reason": "ACCOUNT_NOT_LINKED",
					"metadata": {"redirect_uri": "https://example.com/link"}
				}]
			}
		}`))
	}))
	defer server.Close()

	app, router := newHealthTestApp(t, server.URL, User{
		ID:                42,
		GoogleAccessToken: "access-token",
	})
	app.httpClient = server.Client()

	w := callHealthSummary(t, app, router, "/api/health/summary?today=2026-11-29")

	summary := decodeHealthSummary(t, w)
	if summary.Available {
		t.Error("available debería ser false")
	}
	if summary.Reason != "account_not_linked" {
		t.Fatalf("reason inesperado: %q", summary.Reason)
	}
	if summary.LinkURL != "https://example.com/link" {
		t.Fatalf("linkUrl inesperado: %q", summary.LinkURL)
	}
}

func TestHealthSummaryForbiddenScope(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":403,"message":"Required OAuth scope(s) are missing","details":[{"reason":"MISSING_OAUTH_SCOPE"}]}}`))
	}))
	defer server.Close()

	app, router := newHealthTestApp(t, server.URL, User{
		ID:                42,
		GoogleAccessToken: "access-token",
	})
	app.httpClient = server.Client()

	w := callHealthSummary(t, app, router, "/api/health/summary")

	summary := decodeHealthSummary(t, w)
	if summary.Reason != "scope_missing" {
		t.Fatalf("reason inesperado: %q", summary.Reason)
	}
	if summary.Detail == "" {
		t.Error("detail debería incluir el mensaje de Google Health")
	}
}

func TestHealthSummaryAPINotEnabled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{
			"error": {
				"code": 403,
				"message": "Google Health API has not been used in project 123 before or it is disabled.",
				"status": "PERMISSION_DENIED",
				"details": [{
					"reason": "SERVICE_DISABLED",
					"metadata": {
						"activationUrl": "https://console.example.com/enable",
						"serviceTitle": "Google Health API"
					}
				}]
			}
		}`))
	}))
	defer server.Close()

	app, router := newHealthTestApp(t, server.URL, User{
		ID:                42,
		GoogleAccessToken: "access-token",
	})
	app.httpClient = server.Client()

	w := callHealthSummary(t, app, router, "/api/health/summary")

	summary := decodeHealthSummary(t, w)
	if summary.Reason != "api_not_enabled" {
		t.Fatalf("reason inesperado: %q", summary.Reason)
	}
	if summary.LinkURL != "https://console.example.com/enable" {
		t.Fatalf("linkUrl inesperado: %q", summary.LinkURL)
	}
}

func TestHealthSummaryReturnsWeeklyActivity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.URL.Path == "/users/me/identity":
			_, _ = w.Write([]byte(`{"legacyUserId":"ABC","healthUserId":"123"}`))
		case strings.HasSuffix(r.URL.Path, "/steps/dataPoints:dailyRollUp"):
			_, _ = w.Write([]byte(`{
				"rollupDataPoints": [
					{"civilStartTime":{"date":{"year":2026,"month":11,"day":23}},"steps":{"countSum":"1000"}},
					{"civilStartTime":{"date":{"year":2026,"month":11,"day":24}},"steps":{"countSum":"2500"}}
				]
			}`))
		case strings.HasSuffix(r.URL.Path, "/distance/dataPoints:dailyRollUp"):
			_, _ = w.Write([]byte(`{
				"rollupDataPoints": [
					{"civilStartTime":{"date":{"year":2026,"month":11,"day":23}},"distance":{"millimetersSum":"800000"}},
					{"civilStartTime":{"date":{"year":2026,"month":11,"day":24}},"distance":{"millimetersSum":"2000000"}}
				]
			}`))
		default:
			t.Errorf("ruta inesperada: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	app, router := newHealthTestApp(t, server.URL, User{
		ID:                42,
		GoogleAccessToken: "access-token",
	})
	app.httpClient = server.Client()

	w := callHealthSummary(t, app, router, "/api/health/summary?today=2026-11-29")

	if w.Code != http.StatusOK {
		t.Fatalf("código esperado %d, obtenido %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	summary := decodeHealthSummary(t, w)
	if !summary.Available {
		t.Fatalf("available debería ser true: %+v", summary)
	}
	if summary.HealthUserID != "123" {
		t.Errorf("healthUserId inesperado: %q", summary.HealthUserID)
	}
	if len(summary.Days) != healthSummaryDays {
		t.Fatalf("días esperados %d, obtenidos %d", healthSummaryDays, len(summary.Days))
	}
	if summary.StartDate != "2026-11-23" || summary.EndDate != "2026-11-29" {
		t.Errorf("rango inesperado: %s - %s", summary.StartDate, summary.EndDate)
	}
	if summary.TotalSteps != 3500 {
		t.Errorf("pasos totales esperados 3500, obtenidos %d", summary.TotalSteps)
	}
	if summary.TotalDistanceKm != 2.8 {
		t.Errorf("distancia total esperada 2.8, obtenida %v", summary.TotalDistanceKm)
	}
	if summary.Days[0].Steps != 1000 || summary.Days[0].DistanceKm != 0.8 {
		t.Errorf("primer día inesperado: %+v", summary.Days[0])
	}
	if summary.Days[6].Date != "2026-11-29" || summary.Days[6].Steps != 0 {
		t.Errorf("último día inesperado: %+v", summary.Days[6])
	}
}

func TestHealthSummaryRejectsInvalidToday(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"healthUserId":"123"}`))
	}))
	defer server.Close()

	app, router := newHealthTestApp(t, server.URL, User{
		ID:                42,
		GoogleAccessToken: "access-token",
	})
	app.httpClient = server.Client()

	w := callHealthSummary(t, app, router, "/api/health/summary?today=29-11-2026")

	if w.Code != http.StatusBadRequest {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusBadRequest, w.Code)
	}
}

func TestHealthSummaryRefreshesExpiredToken(t *testing.T) {
	const refreshedToken = "refreshed-access-token"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.URL.Path == "/token":
			_, _ = w.Write([]byte(`{
				"access_token": "` + refreshedToken + `",
				"token_type": "Bearer",
				"expires_in": 3600
			}`))
		case r.URL.Path == "/users/me/identity":
			if got := r.Header.Get("Authorization"); got != "Bearer "+refreshedToken {
				t.Errorf("Authorization inesperado: %q", got)
			}
			_, _ = w.Write([]byte(`{"healthUserId":"123"}`))
		default:
			_, _ = w.Write([]byte(`{"rollupDataPoints":[]}`))
		}
	}))
	defer server.Close()

	expired := time.Now().Add(-time.Hour)
	app, router := newHealthTestApp(t, server.URL, User{
		ID:                 42,
		GoogleAccessToken:  "expired-access-token",
		GoogleRefreshToken: "refresh-token",
		GoogleTokenExpiry:  &expired,
	})
	app.httpClient = server.Client()
	app.oauth.Endpoint = oauth2.Endpoint{TokenURL: server.URL + "/token"}

	w := callHealthSummary(t, app, router, "/api/health/summary?today=2026-11-29")

	if w.Code != http.StatusOK {
		t.Fatalf("código esperado %d, obtenido %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	store, ok := app.tokens.(*fakeTokenStore)
	if !ok {
		t.Fatal("el almacén de tokens no es el doble de prueba")
	}
	if len(store.saved) != 1 {
		t.Fatalf("tokens guardados esperados 1, obtenidos %d", len(store.saved))
	}
	if store.saved[0].AccessToken != refreshedToken {
		t.Errorf("access token guardado inesperado: %q", store.saved[0].AccessToken)
	}
}
