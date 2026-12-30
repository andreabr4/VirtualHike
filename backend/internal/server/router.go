package server

import (
	"net/http"

	"github.com/andreabr4/VirtualHike/backend/internal/handler"
	"github.com/gin-gonic/gin"
)

// Dependencies agrupa los handlers y middleware necesarios para montar las
// rutas HTTP de la aplicación.
type Dependencies struct {
	AuthHandler     *handler.AuthHandler
	HealthHandler   *handler.HealthHandler
	RouteHandler    *handler.RouteHandler
	ProgressHandler *handler.ProgressHandler
	RequireAuth     gin.HandlerFunc
}

// NewRouter construye el motor de Gin con todas las rutas de la API.
func NewRouter(deps Dependencies) *gin.Engine {
	router := gin.Default()
	// No confiamos en cabeceras de proxy para identificar al cliente.
	_ = router.SetTrustedProxies(nil)

	router.GET("/ping", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "pong"})
	})

	api := router.Group("/api")
	{
		authGroup := api.Group("/auth")
		authGroup.GET("/google/login", deps.AuthHandler.GoogleLogin)
		authGroup.GET("/google/callback", deps.AuthHandler.GoogleCallback)
		authGroup.GET("/me", deps.RequireAuth, deps.AuthHandler.Me)
		authGroup.GET("/verify", deps.RequireAuth, deps.AuthHandler.VerifySession)
		authGroup.POST("/logout", deps.AuthHandler.Logout)

		healthGroup := api.Group("/health")
		healthGroup.GET("/summary", deps.RequireAuth, deps.HealthHandler.Summary)

		routesGroup := api.Group("/routes")
		routesGroup.GET("", deps.RouteHandler.List)
		routesGroup.GET("/progress", deps.RequireAuth, deps.ProgressHandler.Progress)
		routesGroup.GET("/:id", deps.RouteHandler.Detail)
		routesGroup.POST("/:id/select", deps.RequireAuth, deps.RouteHandler.Select)
	}

	return router
}
