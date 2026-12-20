package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/MuaazTasawar/watt/backend/internal/httpx"
)

type userKey struct{}

// UserID returns the authenticated user's ID ("" if the request is anonymous).
func UserID(ctx context.Context) string {
	id, _ := ctx.Value(userKey{}).(string)
	return id
}

// WithUserID stores a user ID in ctx.
func WithUserID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, userKey{}, id)
}

// Require rejects requests without a valid bearer token. Browsers cannot set
// headers on WebSocket upgrades, so ?access_token= is accepted as a fallback.
func Require(tokens *Tokens) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw := ""
			if h := r.Header.Get("Authorization"); h != "" {
				scheme, token, ok := strings.Cut(h, " ")
				if !ok || !strings.EqualFold(scheme, "Bearer") {
					httpx.Error(w, http.StatusUnauthorized, "authorization header must be 'Bearer <token>'")
					return
				}
				raw = strings.TrimSpace(token)
			} else if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				// URLs end up in logs and browser history, so a token there is
				// accepted only where nothing else is possible.
				raw = r.URL.Query().Get("access_token")
			}
			if raw == "" {
				httpx.Error(w, http.StatusUnauthorized, "missing access token")
				return
			}
			userID, err := tokens.Verify(raw)
			if err != nil {
				httpx.Error(w, http.StatusUnauthorized, "invalid or expired access token")
				return
			}
			ctx := WithUserID(r.Context(), userID)
			ctx = httpx.WithLogger(ctx, httpx.LoggerFrom(ctx).With("user_id", userID))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
