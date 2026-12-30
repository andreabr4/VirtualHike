package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/andreabr4/VirtualHike/backend/internal/auth"
	"github.com/andreabr4/VirtualHike/backend/internal/health"
	"github.com/andreabr4/VirtualHike/backend/internal/model"
	"github.com/gin-gonic/gin"
)

// fakeProgressStore sustituye a PostgreSQL en los tests del progreso.
type fakeProgressStore struct {
	current *model.UserRoute
	route   model.Route
	days    []model.DailyActivity
	saved   []model.DailyActivity

	getErr  error
	listErr error
	saveErr error
}

func (f *fakeProgressStore) GetRouteSummary(context.Context, int64) (model.Route, error) {
	return f.route, nil
}

func (f *fakeProgressStore) GetCurrentUserRoute(context.Context, int64) (*model.UserRoute, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.current, nil
}

func (f *fakeProgressStore) SaveRouteProgress(
	_ context.Context,
	_ int64,
	days []model.DailyActivity,
) (model.UserRoute, error) {
	if f.saveErr != nil {
		return model.UserRoute{}, f.saveErr
	}

	f.saved = append(f.saved, days...)

	byDate := make(map[string]model.DailyActivity, len(f.days)+len(days))
	for _, day := range f.days {
		byDate[day.Date] = day
	}
	for _, day := range days {
		byDate[day.Date] = day
	}

	f.days = f.days[:0]
	for _, day := range byDate {
		f.days = append(f.days, day)
	}
	sort.Slice(f.days, func(i, j int) bool {
		return f.days[i].Date < f.days[j].Date
	})

	var walked float64
	for _, day := range f.days {
		walked += day.DistanceKm
	}
	if walked > f.route.TotalDistanceKm {
		walked = f.route.TotalDistanceKm
	}

	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	f.current.DistanceWalkedKm = round2(walked)
	f.current.LastSyncAt = &now
	if f.current.DistanceWalkedKm >= f.route.TotalDistanceKm {
		f.current.Status = model.RouteStatusCompleted
		completed := now
		f.current.CompletedAt = &completed
	}

	return *f.current, nil
}

func (f *fakeProgressStore) ListDailyActivity(context.Context, int64) ([]model.DailyActivity, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.days, nil
}

func newProgressTestApp(
	t *testing.T,
	serverURL string,
	user model.User,
	store ProgressStore,
	httpClient *http.Client,
) (*ProgressHandler, *gin.Engine) {
	t.Helper()

	cfg := testConfig()
	oauthCfg := auth.NewOAuthConfig(cfg)
	client := health.NewClient(serverURL, oauthCfg, &fakeTokenStore{}, httpClient)
	progressHandler := NewProgressHandler(store, client)
	users := &fakeUserStore{users: map[int64]model.User{42: user}}

	router := gin.New()
	router.GET(
		"/api/routes/progress",
		newAuthMiddleware(users.GetUserByID),
		progressHandler.Progress,
	)

	return progressHandler, router
}

func callProgress(
	t *testing.T,
	router http.Handler,
	path string,
) *httptest.ResponseRecorder {
	t.Helper()

	token := newSessionToken(t, 42)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(sessionCookie(token))
	router.ServeHTTP(w, req)

	return w
}

func decodeProgress(t *testing.T, w *httptest.ResponseRecorder) routeProgress {
	t.Helper()

	var body routeProgress
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("JSON inválido (%s): %v", w.Body.String(), err)
	}
	return body
}

func TestDistanceFromSteps(t *testing.T) {
	tests := []struct {
		steps int64
		want  float64
	}{
		{steps: 0, want: 0},
		{steps: -100, want: 0},
		{steps: 1000, want: 0.7},
		{steps: 1500, want: 1.05},
		{steps: 10000, want: 7},
		{steps: 1429, want: 1},
	}

	for _, tt := range tests {
		if got := distanceFromSteps(tt.steps); got != tt.want {
			t.Errorf("distanceFromSteps(%d) = %v, esperado %v", tt.steps, got, tt.want)
		}
	}
}

func TestRouteProgressWithoutActiveRoute(t *testing.T) {
	store := &fakeProgressStore{}
	_, router := newProgressTestApp(t, "http://unused", model.User{ID: 42}, store, nil)

	w := callProgress(t, router, "/api/routes/progress")

	if w.Code != http.StatusOK {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusOK, w.Code)
	}

	progress := decodeProgress(t, w)
	if progress.Available {
		t.Error("available debería ser false")
	}
	if progress.Reason != "no_active_route" {
		t.Fatalf("reason inesperado: %q", progress.Reason)
	}
}

func TestRouteProgressRequiresHealthToken(t *testing.T) {
	started := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	store := &fakeProgressStore{
		current: &model.UserRoute{
			ID:        7,
			UserID:    42,
			RouteID:   1,
			Status:    model.RouteStatusInProgress,
			StartedAt: started,
		},
		route: model.Route{ID: 1, Name: "Ruta", TotalDistanceKm: 10},
	}
	_, router := newProgressTestApp(t, "http://unused", model.User{ID: 42}, store, nil)

	w := callProgress(t, router, "/api/routes/progress?today=2026-11-29")

	progress := decodeProgress(t, w)
	if progress.Available {
		t.Error("available debería ser false")
	}
	if progress.Reason != "reauth_required" {
		t.Fatalf("reason inesperado: %q", progress.Reason)
	}
}

func TestRouteProgressSyncsStepsAndCompletesRoute(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.URL.Path == "/users/me/identity":
			_, _ = w.Write([]byte(`{"healthUserId":"123"}`))
		case strings.HasSuffix(r.URL.Path, "/steps/dataPoints:dailyRollUp"):
			_, _ = w.Write([]byte(`{
				"rollupDataPoints": [
					{"civilStartTime":{"date":{"year":2026,"month":11,"day":28}},"steps":{"countSum":"10000"}},
					{"civilStartTime":{"date":{"year":2026,"month":11,"day":29}},"steps":{"countSum":"5000"}}
				]
			}`))
		default:
			t.Errorf("ruta inesperada: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	started := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	store := &fakeProgressStore{
		current: &model.UserRoute{
			ID:        7,
			UserID:    42,
			RouteID:   1,
			Status:    model.RouteStatusInProgress,
			StartedAt: started,
		},
		route: model.Route{
			ID:              1,
			Name:            "Ruta de prueba",
			Continent:       "Europe",
			TotalDistanceKm: 10,
		},
	}
	user := model.User{ID: 42, GoogleAccessToken: "access-token"}
	_, router := newProgressTestApp(t, server.URL, user, store, server.Client())

	w := callProgress(t, router, "/api/routes/progress?today=2026-11-29")

	if w.Code != http.StatusOK {
		t.Fatalf("código esperado %d, obtenido %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	progress := decodeProgress(t, w)
	if !progress.Available {
		t.Fatalf("available debería ser true: %+v", progress)
	}
	if progress.TotalSteps != 15000 {
		t.Errorf("pasos esperados 15000, obtenidos %d", progress.TotalSteps)
	}
	if progress.DistanceWalkedKm != 10 {
		t.Errorf("distancia esperada 10, obtenida %v", progress.DistanceWalkedKm)
	}
	if progress.RemainingDistanceKm != 0 {
		t.Errorf("distancia restante esperada 0, obtenida %v", progress.RemainingDistanceKm)
	}
	if progress.ProgressPercent != 100 {
		t.Errorf("porcentaje esperado 100, obtenido %v", progress.ProgressPercent)
	}
	if progress.UserRoute == nil || progress.UserRoute.Status != model.RouteStatusCompleted {
		t.Errorf("estado esperado COMPLETED: %+v", progress.UserRoute)
	}
	if len(progress.Days) != 2 {
		t.Fatalf("días esperados 2, obtenidos %d", len(progress.Days))
	}
	if len(store.saved) != 2 {
		t.Fatalf("días guardados esperados 2, obtenidos %d", len(store.saved))
	}
	if store.saved[0].DistanceKm != 7 || store.saved[1].DistanceKm != 3.5 {
		t.Errorf("distancias guardadas inesperadas: %+v", store.saved)
	}
}

func TestRouteProgressCompletedDoesNotCallGoogle(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	completed := time.Date(2026, 11, 20, 18, 0, 0, 0, time.UTC)
	started := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	store := &fakeProgressStore{
		current: &model.UserRoute{
			ID:               7,
			UserID:           42,
			RouteID:          1,
			Status:           model.RouteStatusCompleted,
			DistanceWalkedKm: 5,
			StartedAt:        started,
			CompletedAt:      &completed,
		},
		route: model.Route{ID: 1, Name: "Ruta terminada", TotalDistanceKm: 5},
		days: []model.DailyActivity{
			{Date: "2026-11-10", Steps: 2000, DistanceKm: 1.4},
			{Date: "2026-11-11", Steps: 5000, DistanceKm: 3.6},
		},
	}
	_, router := newProgressTestApp(t, server.URL, model.User{ID: 42}, store, server.Client())

	w := callProgress(t, router, "/api/routes/progress?today=2026-11-29")

	progress := decodeProgress(t, w)
	if !progress.Available {
		t.Fatalf("available debería ser true: %+v", progress)
	}
	if called {
		t.Error("no debería consultarse Google Health para una ruta completada")
	}
	if progress.TotalSteps != 7000 {
		t.Errorf("pasos esperados 7000, obtenidos %d", progress.TotalSteps)
	}
}

func TestRouteProgressRejectsInvalidToday(t *testing.T) {
	store := &fakeProgressStore{}
	_, router := newProgressTestApp(t, "http://unused", model.User{ID: 42}, store, nil)

	w := callProgress(t, router, "/api/routes/progress?today=29-11-2026")

	if w.Code != http.StatusBadRequest {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusBadRequest, w.Code)
	}
}
