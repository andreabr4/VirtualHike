package auth

import (
	"github.com/andreabr4/VirtualHike/backend/internal/config"
	"github.com/andreabr4/VirtualHike/backend/internal/health"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// NewOAuthConfig construye la configuración OAuth 2.0 de Google con los
// permisos necesarios para leer la actividad del usuario.
func NewOAuthConfig(cfg config.Config) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     cfg.GoogleClientID,
		ClientSecret: cfg.GoogleClientSecret,
		RedirectURL:  cfg.GoogleRedirectURL,
		Scopes:       []string{"openid", "email", "profile", health.ActivityScope},
		Endpoint:     google.Endpoint,
	}
}
