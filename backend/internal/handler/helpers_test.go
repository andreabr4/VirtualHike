package handler

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/andreabr4/VirtualHike/backend/internal/auth"
	"github.com/andreabr4/VirtualHike/backend/internal/config"
	"github.com/andreabr4/VirtualHike/backend/internal/middleware"
	"github.com/andreabr4/VirtualHike/backend/internal/model"
	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

func testConfig() config.Config {
	return config.Config{
		GoogleClientID:     "test-client-id",
		GoogleClientSecret: "test-client-secret",
		GoogleRedirectURL:  "http://localhost:3000/api/auth/google/callback",
		HealthAPIBaseURL:   "http://unused",
		AppURL:             "http://localhost:3000",
		SessionSecret:      "test-session-secret",
		SessionTTL:         time.Hour,
	}
}

// fakeUserStore sustituye a PostgreSQL en los tests de handlers.
type fakeUserStore struct {
	users map[int64]model.User
	err   error
}

func (f *fakeUserStore) GetUserByID(_ context.Context, id int64) (model.User, error) {
	if f.err != nil {
		return model.User{}, f.err
	}

	user, ok := f.users[id]
	if !ok {
		return model.User{}, model.ErrUserNotFound
	}
	return user, nil
}

func (f *fakeUserStore) UpsertUser(
	_ context.Context,
	googleID, email, name, avatarURL string,
) (model.User, error) {
	if f.err != nil {
		return model.User{}, f.err
	}
	if f.users == nil {
		f.users = make(map[int64]model.User)
	}
	for id, user := range f.users {
		if user.GoogleID == googleID {
			user.Email = email
			user.Name = name
			user.AvatarURL = avatarURL
			f.users[id] = user
			return user, nil
		}
	}

	nextID := int64(1)
	for id := range f.users {
		if id >= nextID {
			nextID = id + 1
		}
	}
	user := model.User{
		ID:        nextID,
		GoogleID:  googleID,
		Email:     email,
		Name:      name,
		AvatarURL: avatarURL,
	}
	f.users[nextID] = user
	return user, nil
}

func newFakeUserStore() *fakeUserStore {
	return &fakeUserStore{
		users: map[int64]model.User{
			42: {
				ID:        42,
				Email:     "hiker@example.com",
				Name:      "Hiker",
				AvatarURL: "https://example.com/avatar.png",
			},
		},
	}
}

// fakeTokenStore guarda los tokens que se persisten durante los tests.
type fakeTokenStore struct {
	saved []*oauth2.Token
}

func (f *fakeTokenStore) SaveGoogleToken(
	_ context.Context,
	_ int64,
	token *oauth2.Token,
) error {
	f.saved = append(f.saved, token)
	return nil
}

func newAuthMiddleware(lookup middleware.UserLookup) gin.HandlerFunc {
	cfg := testConfig()
	return middleware.RequireAuth(cfg.SessionSecret, lookup)
}

func sessionCookie(token string) *http.Cookie {
	return &http.Cookie{Name: auth.SessionCookieName, Value: token}
}

func newSessionToken(t *testing.T, userID int64) string {
	t.Helper()

	cfg := testConfig()
	token, err := auth.NewSessionToken(cfg.SessionSecret, cfg.SessionTTL, userID)
	if err != nil {
		t.Fatalf("no se pudo firmar el token: %v", err)
	}
	return token
}

func newTestAuthHandler(users UserStore, tokens TokenStore) *AuthHandler {
	cfg := testConfig()
	return NewAuthHandler(cfg, auth.NewOAuthConfig(cfg), users, tokens)
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}
