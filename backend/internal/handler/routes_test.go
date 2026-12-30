package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/andreabr4/VirtualHike/backend/internal/model"
	"github.com/gin-gonic/gin"
)

// fakeRouteStore sustituye a PostgreSQL en los tests de rutas.
type fakeRouteStore struct {
	routes  []model.Route
	details map[int64]model.RouteDetail
	active  map[int64]*model.UserRoute
	nextID  int64

	listErr   error
	detailErr error
	existsErr error
	activeErr error
	startErr  error
}

func newFakeRouteStore() *fakeRouteStore {
	appalachian := model.RouteDetail{
		Route: model.Route{
			ID:              1,
			Name:            "Appalachian Trail",
			Continent:       "North America",
			Description:     "Cordillera de los Apalaches.",
			TotalDistanceKm: 3392.51,
		},
		PathGeoJSON: json.RawMessage(`{"type":"LineString","coordinates":[]}`),
	}
	camino := model.RouteDetail{
		Route: model.Route{
			ID:              2,
			Name:            "Camino Francés",
			Continent:       "Europe",
			Description:     "Ruta jacobea.",
			TotalDistanceKm: 780.5,
		},
		PathGeoJSON: json.RawMessage(`{"type":"LineString","coordinates":[]}`),
	}

	return &fakeRouteStore{
		routes: []model.Route{appalachian.Route, camino.Route},
		details: map[int64]model.RouteDetail{
			appalachian.ID: appalachian,
			camino.ID:      camino,
		},
		active: map[int64]*model.UserRoute{},
		nextID: 1,
	}
}

func (f *fakeRouteStore) ListRoutes(context.Context) ([]model.Route, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.routes, nil
}

func (f *fakeRouteStore) GetRouteByID(_ context.Context, id int64) (model.RouteDetail, error) {
	if f.detailErr != nil {
		return model.RouteDetail{}, f.detailErr
	}
	detail, ok := f.details[id]
	if !ok {
		return model.RouteDetail{}, model.ErrRouteNotFound
	}
	return detail, nil
}

func (f *fakeRouteStore) RouteExists(_ context.Context, id int64) (bool, error) {
	if f.existsErr != nil {
		return false, f.existsErr
	}
	_, ok := f.details[id]
	return ok, nil
}

func (f *fakeRouteStore) GetActiveUserRoute(_ context.Context, userID int64) (*model.UserRoute, error) {
	if f.activeErr != nil {
		return nil, f.activeErr
	}
	return f.active[userID], nil
}

func (f *fakeRouteStore) StartUserRoute(
	_ context.Context,
	userID, routeID int64,
) (model.UserRoute, error) {
	if f.startErr != nil {
		return model.UserRoute{}, f.startErr
	}
	if _, ok := f.details[routeID]; !ok {
		return model.UserRoute{}, model.ErrRouteNotFound
	}
	if f.active[userID] != nil {
		return model.UserRoute{}, model.ErrActiveRouteExists
	}

	userRoute := &model.UserRoute{
		ID:        f.nextID,
		UserID:    userID,
		RouteID:   routeID,
		Status:    model.RouteStatusInProgress,
		StartedAt: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC),
	}
	f.nextID++
	f.active[userID] = userRoute

	return *userRoute, nil
}

func newRoutesTestApp(store RouteStore) (*RouteHandler, *gin.Engine) {
	routeHandler := NewRouteHandler(store)
	users := newFakeUserStore()

	router := gin.New()
	router.GET("/api/routes", routeHandler.List)
	router.GET("/api/routes/:id", routeHandler.Detail)
	router.POST(
		"/api/routes/:id/select",
		newAuthMiddleware(users.GetUserByID),
		routeHandler.Select,
	)

	return routeHandler, router
}

func callRoutesRoute(
	t *testing.T,
	router http.Handler,
	method string,
	path string,
	authenticated bool,
) *httptest.ResponseRecorder {
	t.Helper()

	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	if authenticated {
		token := newSessionToken(t, 42)
		req.AddCookie(sessionCookie(token))
	}
	router.ServeHTTP(w, req)

	return w
}

func TestListRoutes(t *testing.T) {
	store := newFakeRouteStore()
	_, router := newRoutesTestApp(store)

	w := callRoutesRoute(t, router, http.MethodGet, "/api/routes", false)

	if w.Code != http.StatusOK {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusOK, w.Code)
	}

	var body struct {
		Routes []model.Route `json:"routes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if len(body.Routes) != 2 {
		t.Fatalf("rutas esperadas 2, obtenidas %d", len(body.Routes))
	}
	if body.Routes[0].Name != "Appalachian Trail" {
		t.Errorf("primera ruta inesperada: %+v", body.Routes[0])
	}
}

func TestListRoutesStoreError(t *testing.T) {
	store := newFakeRouteStore()
	store.listErr = errors.New("base de datos no disponible")
	_, router := newRoutesTestApp(store)

	w := callRoutesRoute(t, router, http.MethodGet, "/api/routes", false)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusInternalServerError, w.Code)
	}
}

func TestRouteDetail(t *testing.T) {
	store := newFakeRouteStore()
	_, router := newRoutesTestApp(store)

	t.Run("ruta existente devuelve el trazado", func(t *testing.T) {
		w := callRoutesRoute(t, router, http.MethodGet, "/api/routes/1", false)

		if w.Code != http.StatusOK {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusOK, w.Code)
		}

		var body struct {
			Route model.RouteDetail `json:"route"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("JSON inválido: %v", err)
		}
		if body.Route.ID != 1 || body.Route.Name != "Appalachian Trail" {
			t.Errorf("ruta inesperada: %+v", body.Route)
		}
		if len(body.Route.PathGeoJSON) == 0 {
			t.Error("falta pathGeoJson en el detalle")
		}
	})

	t.Run("ruta inexistente devuelve 404", func(t *testing.T) {
		w := callRoutesRoute(t, router, http.MethodGet, "/api/routes/99", false)

		if w.Code != http.StatusNotFound {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusNotFound, w.Code)
		}
	})

	t.Run("identificador no válido devuelve 400", func(t *testing.T) {
		w := callRoutesRoute(t, router, http.MethodGet, "/api/routes/abc", false)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("código esperado %d, obtenido %d", http.StatusBadRequest, w.Code)
		}
	})
}

func TestSelectRouteRequiresAuthentication(t *testing.T) {
	store := newFakeRouteStore()
	_, router := newRoutesTestApp(store)

	w := callRoutesRoute(t, router, http.MethodPost, "/api/routes/1/select", false)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusUnauthorized, w.Code)
	}
}

func TestSelectRouteStartsRoute(t *testing.T) {
	store := newFakeRouteStore()
	_, router := newRoutesTestApp(store)

	w := callRoutesRoute(t, router, http.MethodPost, "/api/routes/2/select", true)

	if w.Code != http.StatusCreated {
		t.Fatalf("código esperado %d, obtenido %d: %s", http.StatusCreated, w.Code, w.Body.String())
	}

	var body struct {
		UserRoute model.UserRoute `json:"userRoute"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if body.UserRoute.RouteID != 2 || body.UserRoute.Status != model.RouteStatusInProgress {
		t.Fatalf("ruta de usuario inesperada: %+v", body.UserRoute)
	}
	if store.active[42] == nil || store.active[42].RouteID != 2 {
		t.Error("la ruta activa no se guardó en el almacén")
	}
}

func TestSelectRouteIsIdempotent(t *testing.T) {
	store := newFakeRouteStore()
	store.active[42] = &model.UserRoute{
		ID:      7,
		UserID:  42,
		RouteID: 1,
		Status:  model.RouteStatusInProgress,
	}
	_, router := newRoutesTestApp(store)

	w := callRoutesRoute(t, router, http.MethodPost, "/api/routes/1/select", true)

	if w.Code != http.StatusOK {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusOK, w.Code)
	}
}

func TestSelectRouteConflictsWithAnotherActiveRoute(t *testing.T) {
	store := newFakeRouteStore()
	store.active[42] = &model.UserRoute{
		ID:      7,
		UserID:  42,
		RouteID: 1,
		Status:  model.RouteStatusInProgress,
	}
	_, router := newRoutesTestApp(store)

	w := callRoutesRoute(t, router, http.MethodPost, "/api/routes/2/select", true)

	if w.Code != http.StatusConflict {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusConflict, w.Code)
	}

	var body struct {
		ActiveRouteID int64 `json:"activeRouteId"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if body.ActiveRouteID != 1 {
		t.Errorf("activeRouteId esperado 1, obtenido %d", body.ActiveRouteID)
	}
}

func TestSelectRouteUnknownRoute(t *testing.T) {
	store := newFakeRouteStore()
	_, router := newRoutesTestApp(store)

	w := callRoutesRoute(t, router, http.MethodPost, "/api/routes/99/select", true)

	if w.Code != http.StatusNotFound {
		t.Fatalf("código esperado %d, obtenido %d", http.StatusNotFound, w.Code)
	}
}
