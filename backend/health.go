package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
)

const (
	// healthActivityScope da acceso de sólo lectura a los datos de actividad
	// y forma física: pasos, distancia, ejercicio, etc.
	healthActivityScope = "https://www.googleapis.com/auth/googlehealth.activity_and_fitness.readonly"

	// healthSummaryDays es la ventana que se muestra en el resumen inicial.
	// Una carga corta permite pintar algo útil sin esperar a todo el
	// histórico; el resto se podrá sincronizar en segundo plano más adelante.
	healthSummaryDays = 7

	defaultHealthLinkURL = "https://fitbit.google.com/auth/signup"
)

// errNoHealthToken indica que la cuenta no tiene tokens utilizables y debe
// volver a pasar por el consentimiento de Google.
var errNoHealthToken = errors.New("la cuenta no tiene tokens de Google Health")

// healthSummary es la respuesta de /api/health/summary. Cuando available es
// false, reason explica qué necesita el usuario para poder ver sus datos.
type healthSummary struct {
	Available       bool        `json:"available"`
	Reason          string      `json:"reason,omitempty"`
	Message         string      `json:"message,omitempty"`
	Detail          string      `json:"detail,omitempty"`
	LinkLabel       string      `json:"linkLabel,omitempty"`
	LinkURL         string      `json:"linkUrl,omitempty"`
	HealthUserID    string      `json:"healthUserId,omitempty"`
	StartDate       string      `json:"startDate,omitempty"`
	EndDate         string      `json:"endDate,omitempty"`
	Days            []healthDay `json:"days,omitempty"`
	TotalSteps      int64       `json:"totalSteps"`
	TotalDistanceKm float64     `json:"totalDistanceKm"`
}

type healthDay struct {
	Date       string  `json:"date"`
	Steps      int64   `json:"steps"`
	DistanceKm float64 `json:"distanceKm"`
}

type healthIdentity struct {
	LegacyUserID string `json:"legacyUserId"`
	HealthUserID string `json:"healthUserId"`
}

// handleHealthSummary devuelve la actividad de los últimos días consultando
// Google Health con los tokens guardados durante el inicio de sesión.
func (a *App) handleHealthSummary(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "No autenticado."})
		return
	}

	ctx := c.Request.Context()

	token, err := a.healthToken(ctx, user)
	if errors.Is(err, errNoHealthToken) {
		c.JSON(http.StatusOK, healthUnavailable(
			"reauth_required",
			"Vuelve a iniciar sesión con Google para conceder acceso a tus datos de actividad.",
			"",
			"",
		))
		return
	}
	if err != nil {
		log.Printf("health: no se pudo obtener el token del usuario %d: %v", user.ID, err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "No se pudo contactar con Google Health."})
		return
	}

	identity, err := a.fetchHealthIdentity(ctx, token)
	var linkErr *healthLinkError
	if errors.As(err, &linkErr) {
		linkURL := linkErr.URL
		if linkURL == "" {
			linkURL = defaultHealthLinkURL
		}
		c.JSON(http.StatusOK, healthUnavailable(
			"account_not_linked",
			"Tu cuenta de Google todavía no está vinculada a Google Health. Actívala para que VirtualHike pueda leer tus pasos.",
			"Vincular Google Health",
			linkURL,
		))
		return
	}
	var apiErr *healthAPIError
	if errors.As(err, &apiErr) {
		a.respondHealthAPIError(c, user.ID, "identidad", apiErr)
		return
	}
	if err != nil {
		log.Printf("health: identity del usuario %d: %v", user.ID, err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "No se pudo consultar Google Health."})
		return
	}

	start, err := summaryStartDate(c.Query("today"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	rangeStart := start.AddDate(0, 0, -(healthSummaryDays - 1))
	rangeEnd := start.AddDate(0, 0, 1)

	stepsPoints, err := a.fetchDailyRollUp(ctx, token, "steps", rangeStart, rangeEnd)
	if err != nil {
		a.respondHealthFetchError(c, user.ID, "pasos", err)
		return
	}

	distancePoints, err := a.fetchDailyRollUp(ctx, token, "distance", rangeStart, rangeEnd)
	if err != nil {
		a.respondHealthFetchError(c, user.ID, "distancia", err)
		return
	}

	stepsByDate := make(map[string]int64, len(stepsPoints))
	for _, point := range stepsPoints {
		stepsByDate[point.Date] += point.Steps
	}

	millimetersByDate := make(map[string]int64, len(distancePoints))
	for _, point := range distancePoints {
		millimetersByDate[point.Date] += point.DistanceMM
	}

	days := make([]healthDay, 0, healthSummaryDays)
	var totalSteps int64
	var totalMillimeters int64

	for i := 0; i < healthSummaryDays; i++ {
		date := rangeStart.AddDate(0, 0, i).Format("2006-01-02")
		steps := stepsByDate[date]
		millimeters := millimetersByDate[date]

		days = append(days, healthDay{
			Date:       date,
			Steps:      steps,
			DistanceKm: round2(float64(millimeters) / 1_000_000),
		})
		totalSteps += steps
		totalMillimeters += millimeters
	}

	c.JSON(http.StatusOK, healthSummary{
		Available:       true,
		HealthUserID:    identity.HealthUserID,
		StartDate:       days[0].Date,
		EndDate:         days[len(days)-1].Date,
		Days:            days,
		TotalSteps:      totalSteps,
		TotalDistanceKm: round2(float64(totalMillimeters) / 1_000_000),
	})
}

// respondHealthFetchError traduce los errores de Google Health a la misma
// respuesta que usa el resto del resumen.
func (a *App) respondHealthFetchError(c *gin.Context, userID int64, resource string, err error) {
	var apiErr *healthAPIError
	if errors.As(err, &apiErr) {
		a.respondHealthAPIError(c, userID, resource, apiErr)
		return
	}

	log.Printf("health: no se pudo consultar %s del usuario %d: %v", resource, userID, err)
	c.JSON(http.StatusBadGateway, gin.H{"error": "No se pudieron obtener los datos de Google Health."})
}

// respondHealthAPIError registra el error real de Google Health y devuelve una
// respuesta comprensible. Antes cualquier 403 se traducía a «falta de
// permiso», lo que ocultaba problemas como que la API no estuviera habilitada
// en el proyecto de Google Cloud.
func (a *App) respondHealthAPIError(
	c *gin.Context,
	userID int64,
	resource string,
	apiErr *healthAPIError,
) {
	log.Printf(
		"health: Google Health rechazó %s del usuario %d: HTTP %d reason=%q message=%q",
		resource,
		userID,
		apiErr.StatusCode,
		apiErr.Reason,
		apiErr.Message,
	)

	if apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden {
		c.JSON(http.StatusOK, healthUnavailableForAPIError(apiErr))
		return
	}

	c.JSON(http.StatusBadGateway, gin.H{"error": "No se pudieron obtener los datos de Google Health."})
}

func healthUnavailableForAPIError(apiErr *healthAPIError) healthSummary {
	unavailable := func(reason, message, linkLabel, linkURL string) healthSummary {
		summary := healthUnavailable(reason, message, linkLabel, linkURL)
		summary.Detail = fmt.Sprintf("Google Health: %s (%s)", apiErr.Message, apiErr.Reason)
		return summary
	}

	if apiErr.StatusCode == http.StatusUnauthorized {
		return healthUnavailable(
			"reauth_required",
			"El acceso a Google Health ha caducado. Vuelve a iniciar sesión para renovarlo.",
			"",
			"",
		)
	}

	switch apiErr.Reason {
	case "MISSING_OAUTH_SCOPE":
		return unavailable(
			"scope_missing",
			"No has concedido permiso para leer tu actividad. Vuelve a iniciar sesión y acepta el acceso a los datos de actividad y forma física.",
			"",
			"",
		)
	case "API_PRIVATE_PREVIEW_ACCESS_DENIED":
		return unavailable(
			"api_preview_access_denied",
			"El proyecto de Google Cloud no tiene acceso a la API de Google Health. Revisa que la API esté habilitada en el proyecto correcto y que tengas acceso al programa de desarrolladores.",
			"Ver la configuración",
			"https://console.cloud.google.com/apis/library/health.googleapis.com",
		)
	case "DISALLOWED_OAUTH_SCOPES":
		return unavailable(
			"scope_disallowed",
			"Google Health ha rechazado los permisos solicitados. Vuelve a iniciar sesión para renovar el consentimiento.",
			"",
			"",
		)
	case "DATA_ACCESS_DENIED":
		return unavailable(
			"data_access_denied",
			"Google Health no ha permitido acceder a los datos de esta cuenta. Comprueba que el perfil de Google Health esté activo y vuelve a intentarlo.",
			"",
			"",
		)
	case "SERVICE_DISABLED":
		return unavailable(
			"api_not_enabled",
			"La API de Google Health no está habilitada en el proyecto de Google Cloud. Actívala y espera unos minutos antes de volver a intentarlo.",
			"Abrir Google Cloud",
			nonEmpty(apiErr.LinkURL, "https://console.cloud.google.com/apis/library/health.googleapis.com"),
		)
	}

	lowerMessage := strings.ToLower(apiErr.Message)
	switch {
	case strings.Contains(lowerMessage, "could not mint ubermint"):
		return unavailable(
			"account_link_problem",
			"La autorización se ha completado, pero Google Health no reconoce esta cuenta. Suele ocurrir con cuentas antiguas de Fitbit que aún no se han migrado a una cuenta de Google.",
			"Cómo migrar mi cuenta",
			nonEmpty(apiErr.LinkURL, "https://support.google.com/fitbit/answer/14237024"),
		)
	case strings.Contains(lowerMessage, "has not been used in project") ||
		strings.Contains(lowerMessage, "is disabled"):
		return unavailable(
			"api_not_enabled",
			"La API de Google Health no está habilitada en el proyecto de Google Cloud. Actívala y espera unos minutos antes de volver a intentarlo.",
			"Abrir Google Cloud",
			nonEmpty(apiErr.LinkURL, "https://console.cloud.google.com/apis/library/health.googleapis.com"),
		)
	}

	return unavailable(
		"permission_denied",
		"Google Health ha denegado el acceso a los datos de esta cuenta.",
		"Más información",
		apiErr.LinkURL,
	)
}

func nonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// healthToken devuelve un token válido para llamar a Google Health. Si el
// access token ha caducado, lo renueva con el refresh token y persiste el
// resultado para las siguientes peticiones.
func (a *App) healthToken(ctx context.Context, user User) (*oauth2.Token, error) {
	token := &oauth2.Token{
		AccessToken:  user.GoogleAccessToken,
		RefreshToken: user.GoogleRefreshToken,
		TokenType:    "Bearer",
	}
	if user.GoogleTokenExpiry != nil {
		token.Expiry = *user.GoogleTokenExpiry
	}

	if token.AccessToken != "" && token.Valid() {
		return token, nil
	}

	if token.RefreshToken == "" {
		return nil, errNoHealthToken
	}

	refreshed, err := a.oauth.TokenSource(ctx, token).Token()
	if err != nil {
		var retrieveErr *oauth2.RetrieveError
		if errors.As(err, &retrieveErr) && retrieveErr.ErrorCode == "invalid_grant" {
			return nil, errNoHealthToken
		}
		return nil, fmt.Errorf("renovar token: %w", err)
	}

	if a.tokens != nil {
		if err := a.tokens.SaveGoogleToken(ctx, user.ID, refreshed); err != nil {
			log.Printf("health: no se pudieron guardar los tokens renovados del usuario %d: %v", user.ID, err)
		}
	}

	return refreshed, nil
}

// fetchHealthIdentity comprueba que la cuenta de Google está vinculada a
// Google Health. Si no lo está, devuelve un healthLinkError con la URL de
// vinculación que indique Google.
func (a *App) fetchHealthIdentity(ctx context.Context, token *oauth2.Token) (healthIdentity, error) {
	body, status, err := a.healthRequest(ctx, token, http.MethodGet, "/users/me/identity", nil)
	if err != nil {
		return healthIdentity{}, err
	}

	if status == http.StatusOK {
		var identity healthIdentity
		if err := json.Unmarshal(body, &identity); err != nil {
			return healthIdentity{}, fmt.Errorf("leer identidad de Google Health: %w", err)
		}
		return identity, nil
	}

	apiErr := parseHealthAPIError(status, body)
	if apiErr.StatusCode == http.StatusBadRequest && apiErr.Reason == "ACCOUNT_NOT_LINKED" {
		return healthIdentity{}, &healthLinkError{URL: apiErr.LinkURL}
	}

	return healthIdentity{}, apiErr
}

type dailyRollUpPoint struct {
	Date       string
	Steps      int64
	DistanceMM int64
}

type healthCivilDate struct {
	Year  int `json:"year"`
	Month int `json:"month"`
	Day   int `json:"day"`
}

type healthCivilTime struct {
	Hours   int `json:"hours"`
	Minutes int `json:"minutes"`
	Seconds int `json:"seconds"`
	Nanos   int `json:"nanos"`
}

type healthCivilDateTime struct {
	Date healthCivilDate `json:"date"`
	Time healthCivilTime `json:"time"`
}

type healthCivilInterval struct {
	Start healthCivilDateTime `json:"start"`
	End   healthCivilDateTime `json:"end"`
}

type dailyRollUpRequest struct {
	Range          healthCivilInterval `json:"range"`
	WindowSizeDays int                 `json:"windowSizeDays"`
}

type dailyRollUpResponse struct {
	RollupDataPoints []struct {
		CivilStartTime struct {
			Date healthCivilDate `json:"date"`
		} `json:"civilStartTime"`
		Steps struct {
			CountSum string `json:"countSum"`
		} `json:"steps"`
		Distance struct {
			MillimetersSum string `json:"millimetersSum"`
		} `json:"distance"`
	} `json:"rollupDataPoints"`
	NextPageToken string `json:"nextPageToken"`
}

// fetchDailyRollUp agrega un tipo de dato en ventanas de un día natural. La
// respuesta incluye tanto los pasos como la distancia, aunque la API sólo
// rellena el campo correspondiente al tipo consultado.
func (a *App) fetchDailyRollUp(
	ctx context.Context,
	token *oauth2.Token,
	dataType string,
	start time.Time,
	end time.Time,
) ([]dailyRollUpPoint, error) {
	payload := dailyRollUpRequest{
		Range: healthCivilInterval{
			Start: healthCivilDateTime{Date: civilDate(start)},
			End:   healthCivilDateTime{Date: civilDate(end)},
		},
		WindowSizeDays: 1,
	}

	path := "/users/me/dataTypes/" + dataType + "/dataPoints:dailyRollUp"
	body, status, err := a.healthRequest(ctx, token, http.MethodPost, path, payload)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, parseHealthAPIError(status, body)
	}

	var response dailyRollUpResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("leer respuesta de Google Health: %w", err)
	}

	points := make([]dailyRollUpPoint, 0, len(response.RollupDataPoints))
	for _, item := range response.RollupDataPoints {
		date := item.CivilStartTime.Date
		if date.Year == 0 || date.Month == 0 || date.Day == 0 {
			continue
		}

		steps, _ := strconv.ParseInt(strings.TrimSpace(item.Steps.CountSum), 10, 64)
		millimeters, _ := strconv.ParseInt(
			strings.TrimSpace(item.Distance.MillimetersSum),
			10,
			64,
		)

		points = append(points, dailyRollUpPoint{
			Date:       fmt.Sprintf("%04d-%02d-%02d", date.Year, date.Month, date.Day),
			Steps:      steps,
			DistanceMM: millimeters,
		})
	}

	return points, nil
}

// healthRequest ejecuta una petición autenticada contra Google Health y
// devuelve el cuerpo y el código HTTP, incluso cuando el código no es 2xx,
// para que el llamante pueda interpretar el error de la API.
func (a *App) healthRequest(
	ctx context.Context,
	token *oauth2.Token,
	method string,
	path string,
	payload any,
) ([]byte, int, error) {
	var body io.Reader

	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, fmt.Errorf("serializar petición a Google Health: %w", err)
		}
		body = bytes.NewReader(raw)
	}

	url := strings.TrimRight(a.cfg.HealthAPIBaseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, 0, fmt.Errorf("crear petición a Google Health: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	client := a.httpClient
	if client == nil {
		client = http.DefaultClient
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("llamar a Google Health: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("leer respuesta de Google Health: %w", err)
	}

	return data, resp.StatusCode, nil
}

type healthLinkError struct {
	URL string
}

func (e *healthLinkError) Error() string {
	return "la cuenta no está vinculada a Google Health"
}

type healthAPIError struct {
	StatusCode int
	Reason     string
	Message    string
	LinkURL    string
}

func (e *healthAPIError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("Google Health respondió HTTP %d (%s): %s", e.StatusCode, e.Reason, e.Message)
	}
	return fmt.Sprintf("Google Health respondió HTTP %d: %s", e.StatusCode, e.Message)
}

type healthErrorResponse struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
		Details []struct {
			Reason   string            `json:"reason"`
			Metadata map[string]string `json:"metadata"`
		} `json:"details"`
	} `json:"error"`
}

func parseHealthAPIError(status int, body []byte) *healthAPIError {
	apiErr := &healthAPIError{
		StatusCode: status,
		Message:    fmt.Sprintf("respuesta HTTP %d", status),
	}

	var payload healthErrorResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return apiErr
	}

	if payload.Error.Message != "" {
		apiErr.Message = payload.Error.Message
	}
	for _, detail := range payload.Error.Details {
		if detail.Reason != "" {
			apiErr.Reason = detail.Reason
		}
		if uri := detail.Metadata["redirect_uri"]; uri != "" {
			apiErr.LinkURL = uri
		}
		if uri := detail.Metadata["activationUrl"]; uri != "" {
			apiErr.LinkURL = uri
		}
	}

	return apiErr
}

func healthUnavailable(reason, message, linkLabel, linkURL string) healthSummary {
	return healthSummary{
		Available: false,
		Reason:    reason,
		Message:   message,
		LinkLabel: linkLabel,
		LinkURL:   linkURL,
	}
}

// summaryStartDate interpreta el parámetro opcional today (fecha civil del
// navegador) y, si no llega, usa la fecha del servidor.
func summaryStartDate(raw string) (time.Time, error) {
	if raw == "" {
		now := time.Now()
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC), nil
	}

	day, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return time.Time{}, errors.New("el parámetro today debe tener formato YYYY-MM-DD")
	}

	return day, nil
}

func civilDate(t time.Time) healthCivilDate {
	return healthCivilDate{
		Year:  t.Year(),
		Month: int(t.Month()),
		Day:   t.Day(),
	}
}

func round2(value float64) float64 {
	return math.Round(value*100) / 100
}
