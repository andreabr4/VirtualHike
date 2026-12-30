package handler

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"log"
	"net/http"

	"github.com/andreabr4/VirtualHike/backend/internal/auth"
	"github.com/andreabr4/VirtualHike/backend/internal/config"
	"github.com/andreabr4/VirtualHike/backend/internal/middleware"
	"github.com/andreabr4/VirtualHike/backend/internal/model"
	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
	"google.golang.org/api/idtoken"
)

const (
	stateCookieName    = "vh_oauth_state"
	verifierCookieName = "vh_oauth_verifier"

	// Tiempo máximo para completar el flujo OAuth (10 minutos).
	oauthCookieTTL = 600
)

// UserStore define las operaciones de usuario que necesita el flujo OAuth.
type UserStore interface {
	UpsertUser(ctx context.Context, googleID, email, name, avatarURL string) (model.User, error)
}

// TokenStore define el guardado de tokens de Google Health tras el login.
type TokenStore interface {
	SaveGoogleToken(ctx context.Context, userID int64, token *oauth2.Token) error
}

// AuthHandler agrupa los endpoints de autenticación.
type AuthHandler struct {
	cfg    config.Config
	oauth  *oauth2.Config
	users  UserStore
	tokens TokenStore
}

// NewAuthHandler construye un handler de autenticación con sus dependencias.
func NewAuthHandler(
	cfg config.Config,
	oauthCfg *oauth2.Config,
	users UserStore,
	tokens TokenStore,
) *AuthHandler {
	return &AuthHandler{
		cfg:    cfg,
		oauth:  oauthCfg,
		users:  users,
		tokens: tokens,
	}
}

// GoogleLogin inicia el flujo OAuth: genera un state (protección CSRF) y un
// verifier PKCE, los guarda en cookies y redirige a Google.
func (h *AuthHandler) GoogleLogin(c *gin.Context) {
	if h.cfg.GoogleClientID == "" || h.cfg.GoogleClientSecret == "" {
		log.Println("OAuth: faltan GOOGLE_CLIENT_ID/GOOGLE_CLIENT_SECRET")
		h.redirectAuthError(c, "not_configured")
		return
	}

	state := randomToken()
	verifier := oauth2.GenerateVerifier()

	h.setOAuthCookie(c, stateCookieName, state)
	h.setOAuthCookie(c, verifierCookieName, verifier)

	authOptions := []oauth2.AuthCodeOption{
		oauth2.S256ChallengeOption(verifier),
		// offline permite obtener un refresh_token para consultar Google
		// Health cuando el usuario no está navegando.
		oauth2.AccessTypeOffline,
	}
	// Con force=1 se vuelve a mostrar el consentimiento y Google emite un
	// refresh_token nuevo. Sirve para recuperar permisos revocados o
	// conceder el acceso a Google Health en cuentas ya existentes.
	if c.Query("force") == "1" {
		authOptions = append(authOptions, oauth2.ApprovalForce)
	}

	authURL := h.oauth.AuthCodeURL(state, authOptions...)

	c.Redirect(http.StatusTemporaryRedirect, authURL)
}

// GoogleCallback recibe el código de Google, lo canjea por tokens, verifica el
// ID token, guarda/actualiza al usuario y crea la sesión.
func (h *AuthHandler) GoogleCallback(c *gin.Context) {
	stateCookie, stateErr := c.Cookie(stateCookieName)
	verifier, _ := c.Cookie(verifierCookieName)
	h.clearOAuthCookies(c)

	// El usuario puede cancelar el consentimiento en Google.
	if errParam := c.Query("error"); errParam != "" {
		log.Printf("OAuth cancelado por el usuario: %s", errParam)
		h.redirectAuthError(c, "cancelled")
		return
	}

	state := c.Query("state")
	if stateErr != nil || state == "" ||
		subtle.ConstantTimeCompare([]byte(state), []byte(stateCookie)) != 1 {
		log.Println("OAuth: state inválido o ausente")
		h.redirectAuthError(c, "invalid_state")
		return
	}

	code := c.Query("code")
	if code == "" {
		h.redirectAuthError(c, "invalid_request")
		return
	}

	ctx := c.Request.Context()

	token, err := h.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		log.Printf("OAuth: no se pudo canjear el código: %v", err)
		h.redirectAuthError(c, "exchange_failed")
		return
	}

	if scopes, ok := token.Extra("scope").(string); ok && scopes != "" {
		log.Printf("OAuth: scopes concedidos: %s", scopes)
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		log.Println("OAuth: Google no devolvió id_token")
		h.redirectAuthError(c, "invalid_token")
		return
	}

	payload, err := idtoken.Validate(ctx, rawIDToken, h.cfg.GoogleClientID)
	if err != nil {
		log.Printf("OAuth: id_token inválido: %v", err)
		h.redirectAuthError(c, "invalid_token")
		return
	}

	if verified, ok := payload.Claims["email_verified"].(bool); ok && !verified {
		log.Printf("OAuth: el correo %v no está verificado", payload.Claims["email"])
		h.redirectAuthError(c, "email_not_verified")
		return
	}

	googleID := payload.Subject
	if googleID == "" {
		h.redirectAuthError(c, "invalid_token")
		return
	}

	email, _ := payload.Claims["email"].(string)
	name, _ := payload.Claims["name"].(string)
	avatarURL, _ := payload.Claims["picture"].(string)

	user, err := h.users.UpsertUser(ctx, googleID, email, name, avatarURL)
	if err != nil {
		log.Printf("OAuth: %v", err)
		h.redirectAuthError(c, "server_error")
		return
	}

	// Guardamos el token con el que se consultará Google Health. Un fallo
	// aquí no impide iniciar sesión: el usuario podrá reconectarse desde la
	// interfaz para volver a conceder el acceso.
	if h.tokens != nil {
		if err := h.tokens.SaveGoogleToken(ctx, user.ID, token); err != nil {
			log.Printf("OAuth: no se pudieron guardar los tokens de Google Health: %v", err)
		}
	}

	session, err := auth.NewSessionToken(h.cfg.SessionSecret, h.cfg.SessionTTL, user.ID)
	if err != nil {
		log.Printf("OAuth: no se pudo crear la sesión: %v", err)
		h.redirectAuthError(c, "server_error")
		return
	}

	h.setSessionCookie(c, session)
	c.Redirect(http.StatusSeeOther, h.cfg.AppURL)
}

// Me devuelve el usuario de la sesión actual.
func (h *AuthHandler) Me(c *gin.Context) {
	user, ok := middleware.CurrentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "No autenticado."})
		return
	}

	c.JSON(http.StatusOK, user)
}

// VerifySession confirma que la sesión es válida y devuelve la cuenta
// asociada. Sirve como endpoint de comprobación del middleware RequireAuth.
func (h *AuthHandler) VerifySession(c *gin.Context) {
	user, ok := middleware.CurrentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "No autenticado."})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"authenticated": true,
		"user":          user,
	})
}

// Logout elimina la cookie de sesión.
func (h *AuthHandler) Logout(c *gin.Context) {
	h.clearSessionCookie(c)
	c.Status(http.StatusNoContent)
}

// --- Helpers de cookies -----------------------------------------------------

func (h *AuthHandler) setOAuthCookie(c *gin.Context, name, value string) {
	// SameSite Lax (no Strict): la vuelta desde accounts.google.com es una
	// navegación de otro sitio y con Strict la cookie no se enviaría.
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(name, value, oauthCookieTTL, "/", "", h.cfg.SecureCookies, true)
}

func (h *AuthHandler) clearOAuthCookies(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(stateCookieName, "", -1, "/", "", h.cfg.SecureCookies, true)
	c.SetCookie(verifierCookieName, "", -1, "/", "", h.cfg.SecureCookies, true)
}

func (h *AuthHandler) setSessionCookie(c *gin.Context, value string) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(
		auth.SessionCookieName,
		value,
		int(h.cfg.SessionTTL.Seconds()),
		"/",
		"",
		h.cfg.SecureCookies,
		true,
	)
}

func (h *AuthHandler) clearSessionCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(auth.SessionCookieName, "", -1, "/", "", h.cfg.SecureCookies, true)
}

// redirectAuthError devuelve al frontend con un indicador de error legible.
func (h *AuthHandler) redirectAuthError(c *gin.Context, code string) {
	c.Redirect(http.StatusSeeOther, h.cfg.AppURL+"/?auth=error&reason="+code)
}

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("no se pudo generar un token aleatorio: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
