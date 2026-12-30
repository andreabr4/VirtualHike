package health

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// DefaultLinkURL es la URL que se ofrece cuando Google Health indica que la
// cuenta no está vinculada pero no envía una URL concreta.
const DefaultLinkURL = "https://fitbit.google.com/auth/signup"

// ErrNoToken indica que la cuenta no tiene tokens utilizables y debe volver a
// pasar por el consentimiento de Google.
var ErrNoToken = errors.New("la cuenta no tiene tokens de Google Health")

// Summary es la respuesta de /api/health/summary. Cuando available es false,
// reason explica qué necesita el usuario para poder ver sus datos.
type Summary struct {
	Available       bool    `json:"available"`
	Reason          string  `json:"reason,omitempty"`
	Message         string  `json:"message,omitempty"`
	Detail          string  `json:"detail,omitempty"`
	LinkLabel       string  `json:"linkLabel,omitempty"`
	LinkURL         string  `json:"linkUrl,omitempty"`
	HealthUserID    string  `json:"healthUserId,omitempty"`
	StartDate       string  `json:"startDate,omitempty"`
	EndDate         string  `json:"endDate,omitempty"`
	Days            []Day   `json:"days,omitempty"`
	TotalSteps      int64   `json:"totalSteps"`
	TotalDistanceKm float64 `json:"totalDistanceKm"`
}

// Day es la actividad agregada de un día natural.
type Day struct {
	Date       string  `json:"date"`
	Steps      int64   `json:"steps"`
	DistanceKm float64 `json:"distanceKm"`
}

// Identity es la respuesta de la API de identidad de Google Health.
type Identity struct {
	LegacyUserID string `json:"legacyUserId"`
	HealthUserID string `json:"healthUserId"`
}

// DailyRollUpPoint es un punto agregado de un día natural.
type DailyRollUpPoint struct {
	Date       string
	Steps      int64
	DistanceMM int64
}

// LinkError indica que la cuenta de Google no está vinculada a Google Health.
type LinkError struct {
	URL string
}

func (e *LinkError) Error() string {
	return "la cuenta no está vinculada a Google Health"
}

// APIError recoge el error devuelto por la API REST de Google Health.
type APIError struct {
	StatusCode int
	Reason     string
	Message    string
	LinkURL    string
}

func (e *APIError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("Google Health respondió HTTP %d (%s): %s", e.StatusCode, e.Reason, e.Message)
	}
	return fmt.Sprintf("Google Health respondió HTTP %d: %s", e.StatusCode, e.Message)
}

type errorResponse struct {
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

// ParseAPIError interpreta el cuerpo de error de Google Health.
func ParseAPIError(status int, body []byte) *APIError {
	apiErr := &APIError{
		StatusCode: status,
		Message:    fmt.Sprintf("respuesta HTTP %d", status),
	}

	var payload errorResponse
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

// Unavailable construye un resumen que indica que los datos no están
// disponibles y explica el motivo.
func Unavailable(reason, message, linkLabel, linkURL string) Summary {
	return Summary{
		Available: false,
		Reason:    reason,
		Message:   message,
		LinkLabel: linkLabel,
		LinkURL:   linkURL,
	}
}

// UnavailableForAPIError traduce un error de la API de Google Health a un
// resumen comprensible para el usuario.
func UnavailableForAPIError(apiErr *APIError) Summary {
	unavailable := func(reason, message, linkLabel, linkURL string) Summary {
		summary := Unavailable(reason, message, linkLabel, linkURL)
		summary.Detail = fmt.Sprintf("Google Health: %s (%s)", apiErr.Message, apiErr.Reason)
		return summary
	}

	if apiErr.StatusCode == http.StatusUnauthorized {
		return Unavailable(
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
