package handler

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/andreabr4/VirtualHike/backend/internal/middleware"
	"github.com/andreabr4/VirtualHike/backend/internal/model"
	"github.com/gin-gonic/gin"
)

// RouteStore define las operaciones de rutas que necesitan los handlers. Se
// separa de PostgreSQL para poder sustituirlo por un doble en los tests.
type RouteStore interface {
	ListRoutes(ctx context.Context) ([]model.Route, error)
	GetRouteByID(ctx context.Context, id int64) (model.RouteDetail, error)
	RouteExists(ctx context.Context, id int64) (bool, error)
	GetActiveUserRoute(ctx context.Context, userID int64) (*model.UserRoute, error)
	StartUserRoute(ctx context.Context, userID, routeID int64) (model.UserRoute, error)
}

// RouteHandler atiende los endpoints del catálogo de rutas.
type RouteHandler struct {
	store RouteStore
}

// NewRouteHandler construye el handler con el almacén de rutas indicado.
func NewRouteHandler(store RouteStore) *RouteHandler {
	return &RouteHandler{store: store}
}

// List devuelve el catálogo de rutas disponible.
func (h *RouteHandler) List(c *gin.Context) {
	routes, err := h.store.ListRoutes(c.Request.Context())
	if err != nil {
		log.Printf("routes: no se pudieron listar: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudieron obtener las rutas."})
		return
	}

	c.JSON(http.StatusOK, gin.H{"routes": routes})
}

// Detail devuelve una ruta con su trazado GeoJSON.
func (h *RouteHandler) Detail(c *gin.Context) {
	id, ok := routeIDParam(c)
	if !ok {
		return
	}

	detail, err := h.store.GetRouteByID(c.Request.Context(), id)
	if errors.Is(err, model.ErrRouteNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "La ruta no existe."})
		return
	}
	if err != nil {
		log.Printf("routes: no se pudo obtener la ruta %d: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo obtener la ruta."})
		return
	}

	c.JSON(http.StatusOK, gin.H{"route": detail})
}

// Select inicia la ruta indicada para el usuario de la sesión. Si esa misma
// ruta ya está en curso la respuesta es idempotente; si tiene otra distinta,
// se rechaza porque sólo puede haber una activa.
func (h *RouteHandler) Select(c *gin.Context) {
	user, ok := middleware.CurrentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "No autenticado."})
		return
	}

	id, ok := routeIDParam(c)
	if !ok {
		return
	}

	ctx := c.Request.Context()

	exists, err := h.store.RouteExists(ctx, id)
	if err != nil {
		log.Printf("routes: no se pudo comprobar la ruta %d: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo seleccionar la ruta."})
		return
	}
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "La ruta no existe."})
		return
	}

	active, err := h.store.GetActiveUserRoute(ctx, user.ID)
	if err != nil {
		log.Printf("routes: no se pudo consultar la ruta activa del usuario %d: %v", user.ID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo seleccionar la ruta."})
		return
	}
	if active != nil {
		if active.RouteID == id {
			c.JSON(http.StatusOK, gin.H{"userRoute": active})
			return
		}
		c.JSON(http.StatusConflict, gin.H{
			"error":         "Ya tienes una ruta en curso. Termínala antes de empezar otra.",
			"activeRouteId": active.RouteID,
		})
		return
	}

	userRoute, err := h.store.StartUserRoute(ctx, user.ID, id)
	if errors.Is(err, model.ErrActiveRouteExists) {
		c.JSON(http.StatusConflict, gin.H{
			"error": "Ya tienes una ruta en curso. Termínala antes de empezar otra.",
		})
		return
	}
	if errors.Is(err, model.ErrRouteNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "La ruta no existe."})
		return
	}
	if err != nil {
		log.Printf("routes: no se pudo iniciar la ruta %d del usuario %d: %v", id, user.ID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo seleccionar la ruta."})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"userRoute": userRoute})
}

// routeIDParam valida el identificador de ruta de la URL. Si no es válido
// escribe la respuesta y devuelve false.
func routeIDParam(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "El identificador de la ruta no es válido."})
		return 0, false
	}

	return id, true
}
