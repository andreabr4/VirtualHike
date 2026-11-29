package main

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"strings"
	"time"
)

// Config agrupa toda la configuración leída de variables de entorno.
type Config struct {
	Port string

	DatabaseURL string

	GoogleClientID     string
	GoogleClientSecret string
	GoogleRedirectURL  string

	// HealthAPIBaseURL es la raíz de la API REST de Google Health. Se puede
	// sobrescribir en los tests para apuntar a un servidor local.
	HealthAPIBaseURL string

	// AppURL es la URL del frontend a la que se redirige al usuario tras
	// completar el flujo OAuth.
	AppURL string

	SessionSecret string
	SessionTTL    time.Duration
	SecureCookies bool
}

func loadConfig() Config {
	appURL := getenv("APP_URL", "http://localhost:3000")

	cfg := Config{
		Port:               getenv("PORT", "8080"),
		DatabaseURL:        buildDatabaseURL(),
		GoogleClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),
		GoogleRedirectURL:  getenv("GOOGLE_REDIRECT_URL", "http://localhost:3000/api/auth/google/callback"),
		HealthAPIBaseURL:   getenv("HEALTH_API_BASE_URL", "https://health.googleapis.com/v4"),
		AppURL:             strings.TrimRight(appURL, "/"),
		SessionSecret:      os.Getenv("SESSION_SECRET"),
		SessionTTL:         7 * 24 * time.Hour,
		// En producción el frontend se sirve por HTTPS y la cookie debe ir
		// marcada como Secure. Se puede forzar con COOKIE_SECURE=true.
		SecureCookies: strings.HasPrefix(appURL, "https://"),
	}

	if v := os.Getenv("COOKIE_SECURE"); v != "" {
		cfg.SecureCookies = v == "true" || v == "1"
	}

	if cfg.SessionSecret == "" {
		// Fallback solo para desarrollo: las sesiones se invalidan al
		// reiniciar el servidor. En producción define SESSION_SECRET.
		cfg.SessionSecret = randomToken()
		log.Println("AVISO: SESSION_SECRET no definido; usando un secreto temporal. " +
			"Define SESSION_SECRET para conservar las sesiones al reiniciar.")
	}

	if cfg.GoogleClientID == "" || cfg.GoogleClientSecret == "" {
		log.Println("AVISO: GOOGLE_CLIENT_ID/GOOGLE_CLIENT_SECRET no definidos; " +
			"el inicio de sesión con Google devolverá 503.")
	}

	return cfg
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// buildDatabaseURL construye el DSN de PostgreSQL a partir de las mismas
// variables que usa docker-compose, o usa DATABASE_URL si está definida.
func buildDatabaseURL() string {
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		return dsn
	}

	u := &url.URL{
		Scheme: "postgres",
		User: url.UserPassword(
			getenv("DB_USER", "virtualhike"),
			getenv("DB_PASSWORD", "virtualhike"),
		),
		Host: net.JoinHostPort(
			getenv("DB_HOST", "localhost"),
			getenv("DB_PORT", "5432"),
		),
		Path: "/" + getenv("DB_NAME", "virtualhike"),
	}

	q := u.Query()
	q.Set("sslmode", getenv("DB_SSLMODE", "disable"))
	u.RawQuery = q.Encode()

	return u.String()
}

// randomToken genera un valor aleatorio seguro para usar como state de OAuth
// o como secreto de sesión.
func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("no se pudo generar un token aleatorio: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
