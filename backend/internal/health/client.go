package health

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/andreabr4/VirtualHike/backend/internal/model"
	"golang.org/x/oauth2"
)

const (
	// ActivityScope da acceso de sólo lectura a los datos de actividad
	// y forma física: pasos, distancia, ejercicio, etc.
	ActivityScope = "https://www.googleapis.com/auth/googlehealth.activity_and_fitness.readonly"

	// SummaryDays es la ventana que se muestra en el resumen inicial.
	// Una carga corta permite pintar algo útil sin esperar a todo el
	// histórico; el resto se podrá sincronizar en segundo plano más adelante.
	SummaryDays = 7
)

// TokenStore guarda los tokens de Google Health asociados a una cuenta.
type TokenStore interface {
	SaveGoogleToken(ctx context.Context, userID int64, token *oauth2.Token) error
}

// Client consulta la API REST de Google Health en nombre de un usuario.
type Client struct {
	baseURL    string
	oauthCfg   *oauth2.Config
	tokens     TokenStore
	httpClient *http.Client
}

// NewClient construye un cliente de Google Health. Si httpClient es nil se
// usa uno con un timeout de 15 segundos.
func NewClient(
	baseURL string,
	oauthCfg *oauth2.Config,
	tokens TokenStore,
	httpClient *http.Client,
) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}

	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		oauthCfg:   oauthCfg,
		tokens:     tokens,
		httpClient: httpClient,
	}
}

// Token devuelve un token válido para llamar a Google Health. Si el access
// token ha caducado, lo renueva con el refresh token y persiste el resultado
// para las siguientes peticiones.
func (c *Client) Token(ctx context.Context, user model.User) (*oauth2.Token, error) {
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
		return nil, ErrNoToken
	}

	refreshed, err := c.oauthCfg.TokenSource(ctx, token).Token()
	if err != nil {
		var retrieveErr *oauth2.RetrieveError
		if errors.As(err, &retrieveErr) && retrieveErr.ErrorCode == "invalid_grant" {
			return nil, ErrNoToken
		}
		return nil, fmt.Errorf("renovar token: %w", err)
	}

	if c.tokens != nil {
		if err := c.tokens.SaveGoogleToken(ctx, user.ID, refreshed); err != nil {
			log.Printf("health: no se pudieron guardar los tokens renovados del usuario %d: %v", user.ID, err)
		}
	}

	return refreshed, nil
}

// FetchIdentity comprueba que la cuenta de Google está vinculada a Google
// Health. Si no lo está, devuelve un LinkError con la URL de vinculación que
// indique Google.
func (c *Client) FetchIdentity(ctx context.Context, token *oauth2.Token) (Identity, error) {
	body, status, err := c.request(ctx, token, http.MethodGet, "/users/me/identity", nil)
	if err != nil {
		return Identity{}, err
	}

	if status == http.StatusOK {
		var identity Identity
		if err := json.Unmarshal(body, &identity); err != nil {
			return Identity{}, fmt.Errorf("leer identidad de Google Health: %w", err)
		}
		return identity, nil
	}

	apiErr := ParseAPIError(status, body)
	if apiErr.StatusCode == http.StatusBadRequest && apiErr.Reason == "ACCOUNT_NOT_LINKED" {
		return Identity{}, &LinkError{URL: apiErr.LinkURL}
	}

	return Identity{}, apiErr
}

type civilDate struct {
	Year  int `json:"year"`
	Month int `json:"month"`
	Day   int `json:"day"`
}

type civilTime struct {
	Hours   int `json:"hours"`
	Minutes int `json:"minutes"`
	Seconds int `json:"seconds"`
	Nanos   int `json:"nanos"`
}

type civilDateTime struct {
	Date civilDate `json:"date"`
	Time civilTime `json:"time"`
}

type civilInterval struct {
	Start civilDateTime `json:"start"`
	End   civilDateTime `json:"end"`
}

type dailyRollUpRequest struct {
	Range          civilInterval `json:"range"`
	WindowSizeDays int           `json:"windowSizeDays"`
}

type dailyRollUpResponse struct {
	RollupDataPoints []struct {
		CivilStartTime struct {
			Date civilDate `json:"date"`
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

// FetchDailyRollUp agrega un tipo de dato en ventanas de un día natural. La
// respuesta incluye tanto los pasos como la distancia, aunque la API sólo
// rellena el campo correspondiente al tipo consultado.
func (c *Client) FetchDailyRollUp(
	ctx context.Context,
	token *oauth2.Token,
	dataType string,
	start time.Time,
	end time.Time,
) ([]DailyRollUpPoint, error) {
	payload := dailyRollUpRequest{
		Range: civilInterval{
			Start: civilDateTime{Date: toCivilDate(start)},
			End:   civilDateTime{Date: toCivilDate(end)},
		},
		WindowSizeDays: 1,
	}

	path := "/users/me/dataTypes/" + dataType + "/dataPoints:dailyRollUp"
	body, status, err := c.request(ctx, token, http.MethodPost, path, payload)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, ParseAPIError(status, body)
	}

	var response dailyRollUpResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("leer respuesta de Google Health: %w", err)
	}

	points := make([]DailyRollUpPoint, 0, len(response.RollupDataPoints))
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

		points = append(points, DailyRollUpPoint{
			Date:       fmt.Sprintf("%04d-%02d-%02d", date.Year, date.Month, date.Day),
			Steps:      steps,
			DistanceMM: millimeters,
		})
	}

	return points, nil
}

// request ejecuta una petición autenticada contra Google Health y devuelve el
// cuerpo y el código HTTP, incluso cuando el código no es 2xx, para que el
// llamante pueda interpretar el error de la API.
func (c *Client) request(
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

	url := c.baseURL + path
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, 0, fmt.Errorf("crear petición a Google Health: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	client := c.httpClient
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

func toCivilDate(t time.Time) civilDate {
	return civilDate{
		Year:  t.Year(),
		Month: int(t.Month()),
		Day:   t.Day(),
	}
}
