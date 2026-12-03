package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

// stepLengthMeters es la longitud media de zancada que se usa para convertir
// pasos en distancia. Al no disponer de la altura de cada usuario, se toma un
// valor estándar de 0,70 m por paso (aproximadamente 1 km cada 1.430 pasos).
// Es una constante deliberadamente sencilla y fácil de ajustar.
const stepLengthMeters = 0.70

// DailyActivity es la actividad de un día concreto asociada a una ruta.
type DailyActivity struct {
	Date       string
	Steps      int64
	DistanceKm float64
}

// ProgressStore define las operaciones de persistencia del progreso.
type ProgressStore interface {
	GetRouteSummary(ctx context.Context, id int64) (Route, error)
	GetCurrentUserRoute(ctx context.Context, userID int64) (*UserRoute, error)
	SaveRouteProgress(ctx context.Context, userRouteID int64, days []DailyActivity) (UserRoute, error)
	ListDailyActivity(ctx context.Context, userRouteID int64) ([]DailyActivity, error)
}

// routeProgress es la respuesta de /api/routes/progress. Reutiliza el mismo
// esquema de estados que el resumen de actividad: available=false indica que
// todavía no hay datos que mostrar y reason explica por qué.
type routeProgress struct {
	Available           bool        `json:"available"`
	Reason              string      `json:"reason,omitempty"`
	Message             string      `json:"message,omitempty"`
	Detail              string      `json:"detail,omitempty"`
	LinkLabel           string      `json:"linkLabel,omitempty"`
	LinkURL             string      `json:"linkUrl,omitempty"`
	Route               *Route      `json:"route,omitempty"`
	UserRoute           *UserRoute  `json:"userRoute,omitempty"`
	TotalDistanceKm     float64     `json:"totalDistanceKm"`
	DistanceWalkedKm    float64     `json:"distanceWalkedKm"`
	RemainingDistanceKm float64     `json:"remainingDistanceKm"`
	ProgressPercent     float64     `json:"progressPercent"`
	TotalSteps          int64       `json:"totalSteps"`
	StartDate           string      `json:"startDate,omitempty"`
	EndDate             string      `json:"endDate,omitempty"`
	Days                []healthDay `json:"days,omitempty"`
}

// distanceFromSteps aplica la conversión pasos → kilómetros y redondea a dos
// decimales, que es la precisión que admite la tabla daily_activity.
func distanceFromSteps(steps int64) float64 {
	if steps <= 0 {
		return 0
	}

	return round2(float64(steps) * stepLengthMeters / 1000)
}

// handleRouteProgress devuelve el avance de la ruta actual. Si hay una ruta en
// curso, primero sincroniza los pasos de Google Health desde la última vez y
// recalcula la distancia recorrida; si ya está completada, sólo lee lo que hay
// guardado.
func (a *App) handleRouteProgress(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "No autenticado."})
		return
	}

	today, err := summaryStartDate(c.Query("today"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx := c.Request.Context()

	current, err := a.progress.GetCurrentUserRoute(ctx, user.ID)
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

	route, err := a.progress.GetRouteSummary(ctx, current.RouteID)
	if errors.Is(err, errRouteNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "La ruta no existe."})
		return
	}
	if err != nil {
		log.Printf("progress: no se pudo obtener la ruta %d: %v", current.RouteID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo consultar tu progreso."})
		return
	}

	if current.Status == routeStatusInProgress {
		updated, err := a.syncRouteProgress(ctx, user, *current, today)
		if err != nil {
			if a.respondProgressHealthError(c, user.ID, err) {
				return
			}
			log.Printf("progress: no se pudo sincronizar la ruta %d: %v", current.ID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo actualizar tu progreso."})
			return
		}
		current = &updated
	}

	days, err := a.progress.ListDailyActivity(ctx, current.ID)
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
func (a *App) syncRouteProgress(
	ctx context.Context,
	user User,
	current UserRoute,
	today time.Time,
) (UserRoute, error) {
	token, err := a.healthToken(ctx, user)
	if err != nil {
		return UserRoute{}, err
	}

	if _, err := a.fetchHealthIdentity(ctx, token); err != nil {
		return UserRoute{}, err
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

	points, err := a.fetchDailyRollUp(ctx, token, "steps", start, today.AddDate(0, 0, 1))
	if err != nil {
		return UserRoute{}, err
	}

	days := make([]DailyActivity, 0, len(points))
	for _, point := range points {
		days = append(days, DailyActivity{
			Date:       point.Date,
			Steps:      point.Steps,
			DistanceKm: distanceFromSteps(point.Steps),
		})
	}

	return a.progress.SaveRouteProgress(ctx, current.ID, days)
}

// respondProgressHealthError traduce los errores conocidos de Google Health a
// la respuesta del progreso. Devuelve false si el error no procede de la API.
func (a *App) respondProgressHealthError(c *gin.Context, userID int64, err error) bool {
	if errors.Is(err, errNoHealthToken) {
		c.JSON(http.StatusOK, progressUnavailable(
			"reauth_required",
			"Vuelve a iniciar sesión con Google para conceder acceso a tus datos de actividad.",
			"",
			"",
			"",
		))
		return true
	}

	var linkErr *healthLinkError
	if errors.As(err, &linkErr) {
		linkURL := linkErr.URL
		if linkURL == "" {
			linkURL = defaultHealthLinkURL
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

	var apiErr *healthAPIError
	if errors.As(err, &apiErr) {
		log.Printf(
			"progress: Google Health rechazó la sincronización del usuario %d: HTTP %d reason=%q message=%q",
			userID,
			apiErr.StatusCode,
			apiErr.Reason,
			apiErr.Message,
		)
		base := healthUnavailableForAPIError(apiErr)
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
	route Route,
	current UserRoute,
	days []DailyActivity,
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
	dayList := make([]healthDay, 0, len(days))
	for _, day := range days {
		totalSteps += day.Steps
		dayList = append(dayList, healthDay{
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
func startedOn(userRoute UserRoute) time.Time {
	return civilDay(userRoute.StartedAt)
}

func (s pgRouteStore) GetRouteSummary(ctx context.Context, id int64) (Route, error) {
	const query = `
SELECT id, name, continent, COALESCE(description, ''), total_distance_km
FROM routes
WHERE id = $1`

	var route Route
	err := s.db.QueryRow(ctx, query, id).Scan(
		&route.ID,
		&route.Name,
		&route.Continent,
		&route.Description,
		&route.TotalDistanceKm,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Route{}, errRouteNotFound
	}
	if err != nil {
		return Route{}, fmt.Errorf("buscar ruta: %w", err)
	}

	return route, nil
}

// GetCurrentUserRoute devuelve la ruta activa y, si no hay ninguna, la última
// completada. Así el progreso puede seguir mostrándose al terminar el reto.
func (s pgRouteStore) GetCurrentUserRoute(
	ctx context.Context,
	userID int64,
) (*UserRoute, error) {
	const query = `
SELECT id, user_id, route_id, status, distance_walked_km,
       started_at, completed_at, last_sync_at
FROM user_routes
WHERE user_id = $1
ORDER BY (status = 'IN_PROGRESS') DESC, COALESCE(completed_at, started_at) DESC, id DESC
LIMIT 1`

	userRoute, err := scanUserRoute(s.db.QueryRow(ctx, query, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscar ruta actual: %w", err)
	}

	return &userRoute, nil
}

// SaveRouteProgress guarda la actividad diaria y recalcula la distancia total
// de la ruta a partir de la suma de sus días. El LEAST impide que la distancia
// supere la longitud del recorrido y el estado pasa a COMPLETED al llegar.
func (s pgRouteStore) SaveRouteProgress(
	ctx context.Context,
	userRouteID int64,
	days []DailyActivity,
) (UserRoute, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return UserRoute{}, fmt.Errorf("iniciar transacción de progreso: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, day := range days {
		const query = `
INSERT INTO daily_activity (user_route_id, activity_date, steps, distance_km)
VALUES ($1, $2::date, $3, $4)
ON CONFLICT (user_route_id, activity_date) DO UPDATE
    SET steps = EXCLUDED.steps,
        distance_km = EXCLUDED.distance_km`

		if _, err := tx.Exec(ctx, query, userRouteID, day.Date, day.Steps, day.DistanceKm); err != nil {
			return UserRoute{}, fmt.Errorf("guardar actividad del %s: %w", day.Date, err)
		}
	}

	const update = `
WITH totals AS (
    SELECT COALESCE(SUM(distance_km), 0) AS walked
    FROM daily_activity
    WHERE user_route_id = $1
)
UPDATE user_routes ur
SET distance_walked_km = LEAST(r.total_distance_km, totals.walked),
    status = CASE
        WHEN totals.walked >= r.total_distance_km THEN 'COMPLETED'
        ELSE ur.status
    END,
    completed_at = CASE
        WHEN totals.walked >= r.total_distance_km THEN COALESCE(ur.completed_at, NOW())
        ELSE ur.completed_at
    END,
    last_sync_at = NOW()
FROM routes r, totals
WHERE ur.id = $1 AND r.id = ur.route_id
RETURNING ur.id, ur.user_id, ur.route_id, ur.status, ur.distance_walked_km,
          ur.started_at, ur.completed_at, ur.last_sync_at`

	userRoute, err := scanUserRoute(tx.QueryRow(ctx, update, userRouteID))
	if errors.Is(err, pgx.ErrNoRows) {
		return UserRoute{}, errRouteNotFound
	}
	if err != nil {
		return UserRoute{}, fmt.Errorf("recalcular progreso: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return UserRoute{}, fmt.Errorf("confirmar progreso: %w", err)
	}

	return userRoute, nil
}

func (s pgRouteStore) ListDailyActivity(
	ctx context.Context,
	userRouteID int64,
) ([]DailyActivity, error) {
	const query = `
SELECT to_char(activity_date, 'YYYY-MM-DD'), steps, distance_km
FROM daily_activity
WHERE user_route_id = $1
ORDER BY activity_date`

	rows, err := s.db.Query(ctx, query, userRouteID)
	if err != nil {
		return nil, fmt.Errorf("listar actividad diaria: %w", err)
	}
	defer rows.Close()

	days := make([]DailyActivity, 0)
	for rows.Next() {
		var day DailyActivity
		if err := rows.Scan(&day.Date, &day.Steps, &day.DistanceKm); err != nil {
			return nil, fmt.Errorf("leer actividad diaria: %w", err)
		}
		days = append(days, day)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar actividad diaria: %w", err)
	}

	return days, nil
}
