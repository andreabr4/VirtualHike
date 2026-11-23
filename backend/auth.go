package main

import (
	"crypto/subtle"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/idtoken"
)

const (
	stateCookieName    = "vh_oauth_state"
	verifierCookieName = "vh_oauth_verifier"
	sessionCookieName  = "vh_session"

	// Tiempo máximo para completar el flujo OAuth (10 minutos).
	oauthCookieTTL = 600

	contextUserIDKey = "userID"
)

type App struct {
	cfg   Config
	db    *pgxpool.Pool
	oauth *oauth2.Config
}

func newApp(cfg Config, db *pgxpool.Pool) *App {
	return &App{
		cfg: cfg,
		db:  db,
		oauth: &oauth2.Config{
			ClientID:     cfg.GoogleClientID,
			ClientSecret: cfg.GoogleClientSecret,
			RedirectURL:  cfg.GoogleRedirectURL,
			Scopes:       []string{"openid", "email", "profile"},
			Endpoint:     google.Endpoint,
		},
	}
}

// handleGoogleLogin inicia el flujo OAuth: genera un state (protección CSRF)
// y un verifier PKCE, los guarda en cookies y redirige a Google.
func (a *App) handleGoogleLogin(c *gin.Context) {
	if a.cfg.GoogleClientID == "" || a.cfg.GoogleClientSecret == "" {
		log.Println("OAuth: faltan GOOGLE_CLIENT_ID/GOOGLE_CLIENT_SECRET")
		a.redirectAuthError(c, "not_configured")
		return
	}

	state := randomToken()
	verifier := oauth2.GenerateVerifier()

	a.setOAuthCookie(c, stateCookieName, state)
	a.setOAuthCookie(c, verifierCookieName, verifier)

	authURL := a.oauth.AuthCodeURL(
		state,
		oauth2.S256ChallengeOption(verifier),
		oauth2.AccessTypeOnline,
	)

	c.Redirect(http.StatusTemporaryRedirect, authURL)
}

// handleGoogleCallback recibe el código de Google, lo canjea por tokens,
// verifica el ID token, guarda/actualiza al usuario y crea la sesión.
func (a *App) handleGoogleCallback(c *gin.Context) {
	stateCookie, stateErr := c.Cookie(stateCookieName)
	verifier, _ := c.Cookie(verifierCookieName)
	a.clearOAuthCookies(c)

	// El usuario puede cancelar el consentimiento en Google.
	if errParam := c.Query("error"); errParam != "" {
		log.Printf("OAuth cancelado por el usuario: %s", errParam)
		a.redirectAuthError(c, "cancelled")
		return
	}

	state := c.Query("state")
	if stateErr != nil || state == "" ||
		subtle.ConstantTimeCompare([]byte(state), []byte(stateCookie)) != 1 {
		log.Println("OAuth: state inválido o ausente")
		a.redirectAuthError(c, "invalid_state")
		return
	}

	code := c.Query("code")
	if code == "" {
		a.redirectAuthError(c, "invalid_request")
		return
	}

	ctx := c.Request.Context()

	token, err := a.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		log.Printf("OAuth: no se pudo canjear el código: %v", err)
		a.redirectAuthError(c, "exchange_failed")
		return
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		log.Println("OAuth: Google no devolvió id_token")
		a.redirectAuthError(c, "invalid_token")
		return
	}

	payload, err := idtoken.Validate(ctx, rawIDToken, a.cfg.GoogleClientID)
	if err != nil {
		log.Printf("OAuth: id_token inválido: %v", err)
		a.redirectAuthError(c, "invalid_token")
		return
	}

	if verified, ok := payload.Claims["email_verified"].(bool); ok && !verified {
		log.Printf("OAuth: el correo %v no está verificado", payload.Claims["email"])
		a.redirectAuthError(c, "email_not_verified")
		return
	}

	googleID := payload.Subject
	if googleID == "" {
		a.redirectAuthError(c, "invalid_token")
		return
	}

	email, _ := payload.Claims["email"].(string)
	name, _ := payload.Claims["name"].(string)
	avatarURL, _ := payload.Claims["picture"].(string)

	user, err := a.upsertUser(ctx, googleID, email, name, avatarURL)
	if err != nil {
		log.Printf("OAuth: %v", err)
		a.redirectAuthError(c, "server_error")
		return
	}

	session, err := a.newSessionToken(user.ID)
	if err != nil {
		log.Printf("OAuth: no se pudo crear la sesión: %v", err)
		a.redirectAuthError(c, "server_error")
		return
	}

	a.setSessionCookie(c, session)
	c.Redirect(http.StatusSeeOther, a.cfg.AppURL)
}

// handleMe devuelve el usuario de la sesión actual.
func (a *App) handleMe(c *gin.Context) {
	userID := c.GetInt64(contextUserIDKey)

	user, err := a.getUserByID(c.Request.Context(), userID)
	if errors.Is(err, pgx.ErrNoRows) {
		a.clearSessionCookie(c)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Sesión no válida."})
		return
	}
	if err != nil {
		log.Printf("auth/me: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error interno."})
		return
	}

	c.JSON(http.StatusOK, user)
}

// handleLogout elimina la cookie de sesión.
func (a *App) handleLogout(c *gin.Context) {
	a.clearSessionCookie(c)
	c.Status(http.StatusNoContent)
}

// requireAuth valida el JWT de la cookie de sesión y deja el ID del usuario
// disponible en el contexto de Gin.
func (a *App) requireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		rawToken, err := c.Cookie(sessionCookieName)
		if err != nil || rawToken == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "No autenticado."})
			return
		}

		claims := &sessionClaims{}
		token, err := jwt.ParseWithClaims(
			rawToken,
			claims,
			func(*jwt.Token) (any, error) { return []byte(a.cfg.SessionSecret), nil },
			jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		)
		if err != nil || !token.Valid || claims.UserID == 0 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Sesión no válida."})
			return
		}

		c.Set(contextUserIDKey, claims.UserID)
		c.Next()
	}
}

type sessionClaims struct {
	UserID int64 `json:"uid"`
	jwt.RegisteredClaims
}

func (a *App) newSessionToken(userID int64) (string, error) {
	now := time.Now()

	claims := sessionClaims{
		UserID: userID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.FormatInt(userID, 10),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(a.cfg.SessionTTL)),
		},
	}

	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).
		SignedString([]byte(a.cfg.SessionSecret))
}

// --- Helpers de cookies -----------------------------------------------------

func (a *App) setOAuthCookie(c *gin.Context, name, value string) {
	// SameSite Lax (no Strict): la vuelta desde accounts.google.com es una
	// navegación de otro sitio y con Strict la cookie no se enviaría.
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(name, value, oauthCookieTTL, "/", "", a.cfg.SecureCookies, true)
}

func (a *App) clearOAuthCookies(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(stateCookieName, "", -1, "/", "", a.cfg.SecureCookies, true)
	c.SetCookie(verifierCookieName, "", -1, "/", "", a.cfg.SecureCookies, true)
}

func (a *App) setSessionCookie(c *gin.Context, value string) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(
		sessionCookieName,
		value,
		int(a.cfg.SessionTTL.Seconds()),
		"/",
		"",
		a.cfg.SecureCookies,
		true,
	)
}

func (a *App) clearSessionCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(sessionCookieName, "", -1, "/", "", a.cfg.SecureCookies, true)
}

// redirectAuthError devuelve al frontend con un indicador de error legible.
func (a *App) redirectAuthError(c *gin.Context, code string) {
	c.Redirect(http.StatusSeeOther, a.cfg.AppURL+"/?auth=error&reason="+code)
}
