package main

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

func main() {
	cfg := loadConfig()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	db, err := connectDB(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("base de datos: %v", err)
	}
	defer db.Close()

	if err := migrate(ctx, db); err != nil {
		log.Fatalf("migración: %v", err)
	}

	app := newApp(cfg, db)

	router := gin.Default()
	// No confiamos en cabeceras de proxy para identificar al cliente.
	_ = router.SetTrustedProxies(nil)

	router.GET("/ping", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "pong"})
	})

	api := router.Group("/api")
	{
		auth := api.Group("/auth")
		auth.GET("/google/login", app.handleGoogleLogin)
		auth.GET("/google/callback", app.handleGoogleCallback)
		auth.GET("/me", app.requireAuth(), app.handleMe)
		auth.GET("/verify", app.requireAuth(), app.handleVerifySession)
		auth.POST("/logout", app.handleLogout)

		health := api.Group("/health")
		health.GET("/summary", app.requireAuth(), app.handleHealthSummary)

		routes := api.Group("/routes")
		routes.GET("", app.handleListRoutes)
		routes.GET("/progress", app.requireAuth(), app.handleRouteProgress)
		routes.GET("/:id", app.handleRouteDetail)
		routes.POST("/:id/select", app.requireAuth(), app.handleSelectRoute)
	}

	if err := router.Run(":" + cfg.Port); err != nil {
		log.Fatalf("servidor: %v", err)
	}
}
