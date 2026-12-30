package handler

import (
	"errors"
	"log"
	"net/http"

	"github.com/andreabr4/VirtualHike/backend/internal/health"
	"github.com/andreabr4/VirtualHike/backend/internal/middleware"
	"github.com/gin-gonic/gin"
)

// HealthHandler atiende el resumen de actividad de Google Health.
type HealthHandler struct {
	client *health.Client
}

// NewHealthHandler construye el handler con el cliente de Google Health.
func NewHealthHandler(client *health.Client) *HealthHandler {
	return &HealthHandler{client: client}
}

// Summary devuelve la actividad de los últimos días consultando Google Health
// con los tokens guardados durante el inicio de sesión.
func (h *HealthHandler) Summary(c *gin.Context) {
	user, ok := middleware.CurrentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "No autenticado."})
		return
	}

	ctx := c.Request.Context()

	token, err := h.client.Token(ctx, user)
	if errors.Is(err, health.ErrNoToken) {
		c.JSON(http.StatusOK, health.Unavailable(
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

	identity, err := h.client.FetchIdentity(ctx, token)
	var linkErr *health.LinkError
	if errors.As(err, &linkErr) {
		linkURL := linkErr.URL
		if linkURL == "" {
			linkURL = health.DefaultLinkURL
		}
		c.JSON(http.StatusOK, health.Unavailable(
			"account_not_linked",
			"Tu cuenta de Google todavía no está vinculada a Google Health. Actívala para que VirtualHike pueda leer tus pasos.",
			"Vincular Google Health",
			linkURL,
		))
		return
	}
	var apiErr *health.APIError
	if errors.As(err, &apiErr) {
		h.respondHealthAPIError(c, user.ID, "identidad", apiErr)
		return
	}
	if err != nil {
		log.Printf("health: identity del usuario %d: %v", user.ID, err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "No se pudo consultar Google Health."})
		return
	}

	start, err := parseTodayParam(c.Query("today"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	rangeStart := start.AddDate(0, 0, -(health.SummaryDays - 1))
	rangeEnd := start.AddDate(0, 0, 1)

	stepsPoints, err := h.client.FetchDailyRollUp(ctx, token, "steps", rangeStart, rangeEnd)
	if err != nil {
		h.respondHealthFetchError(c, user.ID, "pasos", err)
		return
	}

	distancePoints, err := h.client.FetchDailyRollUp(ctx, token, "distance", rangeStart, rangeEnd)
	if err != nil {
		h.respondHealthFetchError(c, user.ID, "distancia", err)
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

	days := make([]health.Day, 0, health.SummaryDays)
	var totalSteps int64
	var totalMillimeters int64

	for i := 0; i < health.SummaryDays; i++ {
		date := rangeStart.AddDate(0, 0, i).Format("2006-01-02")
		steps := stepsByDate[date]
		millimeters := millimetersByDate[date]

		days = append(days, health.Day{
			Date:       date,
			Steps:      steps,
			DistanceKm: round2(float64(millimeters) / 1_000_000),
		})
		totalSteps += steps
		totalMillimeters += millimeters
	}

	c.JSON(http.StatusOK, health.Summary{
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
func (h *HealthHandler) respondHealthFetchError(
	c *gin.Context,
	userID int64,
	resource string,
	err error,
) {
	var apiErr *health.APIError
	if errors.As(err, &apiErr) {
		h.respondHealthAPIError(c, userID, resource, apiErr)
		return
	}

	log.Printf("health: no se pudo consultar %s del usuario %d: %v", resource, userID, err)
	c.JSON(http.StatusBadGateway, gin.H{"error": "No se pudieron obtener los datos de Google Health."})
}

// respondHealthAPIError registra el error real de Google Health y devuelve una
// respuesta comprensible. Antes cualquier 403 se traducía a «falta de
// permiso», lo que ocultaba problemas como que la API no estuviera habilitada
// en el proyecto de Google Cloud.
func (h *HealthHandler) respondHealthAPIError(
	c *gin.Context,
	userID int64,
	resource string,
	apiErr *health.APIError,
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
		c.JSON(http.StatusOK, health.UnavailableForAPIError(apiErr))
		return
	}

	c.JSON(http.StatusBadGateway, gin.H{"error": "No se pudieron obtener los datos de Google Health."})
}
