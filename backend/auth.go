package main

import (
	"crypto/subtle"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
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
	cfg        Config
	db         *pgxpool.Pool
	users      UserStore
	tokens     TokenStore
	routes     RouteStore
	progress   ProgressStore
	oauth      *oauth2.Config
	httpClient *http.Client
}

func newApp(cfg Config, db *pgxpool.Pool) *App {
	return &App{
		cfg:        cfg,
		db:         db,
		users:      pgUserStore{db: db},
		tokens:     pgTokenStore{db: db},
		routes:     pgRouteStore{db: db},
		progress:   pgRouteStore{db: db},
		httpClient: &http.Client{Timeout: 15 * time.Second},
		oauth: &oauth2.Config{
			ClientID:     cfg.GoogleClientID,
			ClientSecret: cfg.GoogleClientSecret,
			RedirectURL:  cfg.GoogleRedirectURL,
			Scopes:       []string{"openid", "email", "profile", healthActivityScope},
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

	authURL := a.oauth.AuthCodeURL(state, authOptions...)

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

	if scopes, ok := token.Extra("scope").(string); ok && scopes != "" {
		log.Printf("OAuth: scopes concedidos: %s", scopes)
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

	// Guardamos el token con el que se consultará Google Health. Un fallo
	// aquí no impide iniciar sesión: el usuario podrá reconectarse desde la
	// interfaz para volver a conceder el acceso.
	if a.tokens != nil {
		if err := a.tokens.SaveGoogleToken(ctx, user.ID, token); err != nil {
			log.Printf("OAuth: no se pudieron guardar los tokens de Google Health: %v", err)
		}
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
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "No autenticado."})
		return
	}

	c.JSON(http.StatusOK, user)
}

// handleVerifySession confirma que la sesión es válida y devuelve la cuenta
// asociada. Sirve como endpoint de comprobación del middleware RequireAuth.
func (a *App) handleVerifySession(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "No autenticado."})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"authenticated": true,
		"user":          user,
	})
}

// handleLogout elimina la cookie de sesión.
func (a *App) handleLogout(c *gin.Context) {
	a.clearSessionCookie(c)
	c.Status(http.StatusNoContent)
}

// requireAuth aplica el middleware reutilizable RequireAuth con la
// configuración y el almacén de usuarios de esta aplicación.
func (a *App) requireAuth() gin.HandlerFunc {
	return RequireAuth(a.cfg.SessionSecret, a.users.GetUserByID)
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
