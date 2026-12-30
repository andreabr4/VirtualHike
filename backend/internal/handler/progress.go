package handler

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/andreabr4/VirtualHike/backend/internal/health"
	"github.com/andreabr4/VirtualHike/backend/internal/middleware"
	"github.com/andreabr4/VirtualHike/backend/internal/model"
	"github.com/gin-gonic/gin"
)

// stepLengthMeters es la longitud media de zancada que se usa para convertir
// pasos en distancia. Al no disponer de la altura de cada usuario, se toma un
// valor estándar de 0,70 m por paso (aproximadamente 1 km cada 1.430 pasos).
// Es una constante deliberadamente sencilla y fácil de ajustar.
const stepLengthMeters = 0.70

// ProgressStore define las operaciones de persistencia del progreso.
type ProgressStore interface {
	GetRouteSummary(ctx context.Context, id int64) (model.Route, error)
	GetCurrentUserRoute(ctx context.Context, userID int64) (*model.UserRoute, error)
	SaveRouteProgress(ctx context.Context, userRouteID int64, days []model.DailyActivity) (model.UserRoute, error)
	ListDailyActivity(ctx context.Context, userRouteID int64) ([]model.DailyActivity, error)
}

// ProgressHandler atiende el progreso de la ruta actual.
type ProgressHandler struct {
	store        ProgressStore
	healthClient *health.Client
}

// NewProgressHandler construye el handler con su almacén y cliente de salud.
func NewProgressHandler(store ProgressStore, healthClient *health.Client) *ProgressHandler {
	return &ProgressHandler{
		store:        store,
		healthClient: healthClient,
	}
}

// routeProgress es la respuesta de /api/routes/progress. Reutiliza el mismo
// esquema de estados que el resumen de actividad: available=false indica que
// todavía no hay datos que mostrar y reason explica por qué.
type routeProgress struct {
	Available           bool             `json:"available"`
	Reason              string           `json:"reason,omitempty"`
	Message             string           `json:"message,omitempty"`
	Detail              string           `json:"detail,omitempty"`
	LinkLabel           string           `json:"linkLabel,omitempty"`
	LinkURL             string           `json:"linkUrl,omitempty"`
	Route               *model.Route     `json:"route,omitempty"`
	UserRoute           *model.UserRoute `json:"userRoute,omitempty"`
	TotalDistanceKm     float64          `json:"totalDistanceKm"`
	DistanceWalkedKm    float64          `json:"distanceWalkedKm"`
	RemainingDistanceKm float64          `json:"remainingDistanceKm"`
	ProgressPercent     float64          `json:"progressPercent"`
	TotalSteps          int64            `json:"totalSteps"`
	StartDate           string           `json:"startDate,omitempty"`
	EndDate             string           `json:"endDate,omitempty"`
	Days                []health.Day     `json:"days,omitempty"`
}

// distanceFromSteps aplica la conversión pasos → kilómetros y redondea a dos
// decimales, que es la precisión que admite la tabla daily_activity.
func distanceFromSteps(steps int64) float64 {
	if steps <= 0 {
		return 0
	}

	return round2(float64(steps) * stepLengthMeters / 1000)
}

// Progress devuelve el avance de la ruta actual. Si hay una ruta en curso,
// primero sincroniza los pasos de Google Health desde la última vez y
// recalcula la distancia recorrida; si ya está completada, sólo lee lo que hay
// guardado.
func (h *ProgressHandler) Progress(c *gin.Context) {
	user, ok := middleware.CurrentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "No autenticado."})
		return
	}

	today, err := parseTodayParam(c.Query("today"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx := c.Request.Context()

	current, err := h.store.GetCurrentUserRoute(ctx, user.ID)
	if err != nil {
		log.Printf("progress: no se pudo consultar la ruta del usuario %d: %v", user.ID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo consultar tu progreso."})
		return
	}
	if current == nil {
		c.JSON(http.StatusOK, progressUnavailable(
			"no_active_route",
			"Todavía no has elegido ninguna ruta.",
			"",
			"",
			"",
		))
		return
	}

	route, err := h.store.GetRouteSummary(ctx, current.RouteID)
	if errors.Is(err, model.ErrRouteNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "La ruta no existe."})
		return
	}
	if err != nil {
		log.Printf("progress: no se pudo obtener la ruta %d: %v", current.RouteID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo consultar tu progreso."})
		return
	}

	if current.Status == model.RouteStatusInProgress {
		updated, err := h.syncRouteProgress(ctx, user, *current, today)
		if err != nil {
			if h.respondProgressHealthError(c, user.ID, err) {
				return
			}
			log.Printf("progress: no se pudo sincronizar la ruta %d: %v", current.ID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo actualizar tu progreso."})
			return
		}
		current = &updated
	}

	days, err := h.store.ListDailyActivity(ctx, current.ID)
	if err != nil {
		log.Printf("progress: no se pudo leer la actividad de la ruta %d: %v", current.ID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo consultar tu progreso."})
		return
	}

	c.JSON(http.StatusOK, buildRouteProgress(route, *current, days))
}

// syncRouteProgress pide a Google Health los pasos desde la última
// sincronización (o desde el inicio de la ruta) y los guarda día a día. La
// distancia total se recalcula a partir de esas filas, de modo que repetir la
// sincronización no duplica kilómetros.
func (h *ProgressHandler) syncRouteProgress(
	ctx context.Context,
	user model.User,
	current model.UserRoute,
	today time.Time,
) (model.UserRoute, error) {
	token, err := h.healthClient.Token(ctx, user)
	if err != nil {
		return model.UserRoute{}, err
	}

	if _, err := h.healthClient.FetchIdentity(ctx, token); err != nil {
		return model.UserRoute{}, err
	}

	start := startedOn(current)
	if current.LastSyncAt != nil {
		lastSync := civilDay(*current.LastSyncAt)
		if lastSync.After(start) {
			start = lastSync
		}
	}
	if start.After(today) {
		start = today
	}

	points, err := h.healthClient.FetchDailyRollUp(ctx, token, "steps", start, today.AddDate(0, 0, 1))
	if err != nil {
		return model.UserRoute{}, err
	}

	days := make([]model.DailyActivity, 0, len(points))
	for _, point := range points {
		days = append(days, model.DailyActivity{
			Date:       point.Date,
			Steps:      point.Steps,
			DistanceKm: distanceFromSteps(point.Steps),
		})
	}

	return h.store.SaveRouteProgress(ctx, current.ID, days)
}

// respondProgressHealthError traduce los errores conocidos de Google Health a
// la respuesta del progreso. Devuelve false si el error no procede de la API.
func (h *ProgressHandler) respondProgressHealthError(
	c *gin.Context,
	userID int64,
	err error,
) bool {
	if errors.Is(err, health.ErrNoToken) {
		c.JSON(http.StatusOK, progressUnavailable(
			"reauth_required",
			"Vuelve a iniciar sesión con Google para conceder acceso a tus datos de actividad.",
			"",
			"",
			"",
		))
		return true
	}

	var linkErr *health.LinkError
	if errors.As(err, &linkErr) {
		linkURL := linkErr.URL
		if linkURL == "" {
			linkURL = health.DefaultLinkURL
		}
		c.JSON(http.StatusOK, progressUnavailable(
			"account_not_linked",
			"Tu cuenta de Google todavía no está vinculada a Google Health. Actívala para que VirtualHike pueda leer tus pasos.",
			"Vincular Google Health",
			linkURL,
			"",
		))
		return true
	}

	var apiErr *health.APIError
	if errors.As(err, &apiErr) {
		log.Printf(
			"progress: Google Health rechazó la sincronización del usuario %d: HTTP %d reason=%q message=%q",
			userID,
			apiErr.StatusCode,
			apiErr.Reason,
			apiErr.Message,
		)
		base := health.UnavailableForAPIError(apiErr)
		c.JSON(http.StatusOK, progressUnavailable(
			base.Reason,
			base.Message,
			base.LinkLabel,
			base.LinkURL,
			base.Detail,
		))
		return true
	}

	return false
}

func progressUnavailable(reason, message, linkLabel, linkURL, detail string) routeProgress {
	return routeProgress{
		Available: false,
		Reason:    reason,
		Message:   message,
		LinkLabel: linkLabel,
		LinkURL:   linkURL,
		Detail:    detail,
	}
}

func buildRouteProgress(
	route model.Route,
	current model.UserRoute,
	days []model.DailyActivity,
) routeProgress {
	walked := current.DistanceWalkedKm
	if walked > route.TotalDistanceKm {
		walked = route.TotalDistanceKm
	}
	if walked < 0 {
		walked = 0
	}

	remaining := round2(route.TotalDistanceKm - walked)
	percent := 0.0
	if route.TotalDistanceKm > 0 {
		percent = round2(walked / route.TotalDistanceKm * 100)
	}

	var totalSteps int64
	dayList := make([]health.Day, 0, len(days))
	for _, day := range days {
		totalSteps += day.Steps
		dayList = append(dayList, health.Day{
			Date:       day.Date,
			Steps:      day.Steps,
			DistanceKm: day.DistanceKm,
		})
	}

	progress := routeProgress{
		Available:           true,
		Route:               &route,
		UserRoute:           &current,
		TotalDistanceKm:     route.TotalDistanceKm,
		DistanceWalkedKm:    round2(walked),
		RemainingDistanceKm: remaining,
		ProgressPercent:     percent,
		TotalSteps:          totalSteps,
	}
	if len(dayList) > 0 {
		progress.StartDate = dayList[0].Date
		progress.EndDate = dayList[len(dayList)-1].Date
		progress.Days = dayList
	}

	return progress
}

func civilDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// startedOn devuelve la fecha de inicio de la ruta. La primera sincronización
// incluye el día completo de la selección: es una simplificación consciente y
// no se descuentan los pasos dados antes de elegir la ruta esa misma jornada.
func startedOn(userRoute model.UserRoute) time.Time {
	return civilDay(userRoute.StartedAt)
}
