package auth

import (
	"errors"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/time/rate"

	"github.com/MuaazTasawar/watt/backend/internal/httpx"
)

// Handler serves /auth endpoints and /me.
type Handler struct {
	store   *Store
	tokens  *Tokens
	limiter *ipLimiter
}

func NewHandler(store *Store, tokens *Tokens) *Handler {
	// 20 attempts per minute per IP, bursts of 10: blunts credential stuffing
	// while tolerating carrier-grade NAT (many mobile users share one IP).
	return &Handler{store: store, tokens: tokens, limiter: newIPLimiter(rate.Every(3*time.Second), 10)}
}

// Routes returns the public (unauthenticated) auth routes. Only the
// password-guessable endpoints are rate limited; refresh tokens are 256-bit
// random values, so limiting refresh would only hurt users behind shared IPs.
func (h *Handler) Routes() chi.Router {
	r := chi.NewRouter()
	r.With(h.limiter.middleware).Post("/register", h.register)
	r.With(h.limiter.middleware).Post("/login", h.login)
	r.Post("/refresh", h.refresh)
	r.Post("/logout", h.logout)
	return r
}

type tokenResponse struct {
	User         *User     `json:"user"`
	TokenType    string    `json:"token_type"`
	AccessToken  string    `json:"access_token"`
	ExpiresAt    time.Time `json:"expires_at"`
	RefreshToken string    `json:"refresh_token"`
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Name     string `json:"name"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	email, err := normalizeEmail(in.Email)
	if err != nil {
		httpx.Fail(w, r, httpx.BadRequest(err.Error()))
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 80 {
		httpx.Fail(w, r, httpx.BadRequest("name must be 1-80 characters"))
		return
	}
	if err := ValidatePassword(in.Password); err != nil {
		httpx.Fail(w, r, httpx.BadRequest(err.Error()))
		return
	}
	hash, err := HashPassword(in.Password)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	user, err := h.store.CreateUser(r.Context(), email, name, hash)
	if errors.Is(err, ErrEmailTaken) {
		httpx.Fail(w, r, httpx.Conflict("an account with this email already exists"))
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	h.respondWithTokens(w, r, http.StatusCreated, user, "")
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	invalid := httpx.Unauthorized("invalid email or password")
	user, hash, err := h.store.UserByEmail(r.Context(), strings.TrimSpace(in.Email))
	if errors.Is(err, ErrNotFound) {
		_, _ = VerifyPassword(in.Password, dummyHash) // equalize timing
		httpx.Fail(w, r, invalid)
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	ok, err := VerifyPassword(in.Password, hash)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if !ok {
		httpx.Fail(w, r, invalid)
		return
	}
	h.respondWithTokens(w, r, http.StatusOK, user, "")
}

func (h *Handler) refresh(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	userID, newRefresh, err := h.store.RotateRefresh(r.Context(), in.RefreshToken)
	if errors.Is(err, ErrInvalidRefresh) {
		httpx.Fail(w, r, httpx.Unauthorized("invalid or expired refresh token"))
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	user, err := h.store.UserByID(r.Context(), userID)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	h.respondWithTokens(w, r, http.StatusOK, user, newRefresh)
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if err := h.store.RevokeRefresh(r.Context(), in.RefreshToken); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Me returns the authenticated user. Mount behind Require.
func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	user, err := h.store.UserByID(r.Context(), UserID(r.Context()))
	if errors.Is(err, ErrNotFound) {
		httpx.Fail(w, r, httpx.Unauthorized("account no longer exists"))
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, user)
}

// respondWithTokens issues an access token and, when refresh is empty, a new
// refresh-token family.
func (h *Handler) respondWithTokens(w http.ResponseWriter, r *http.Request, status int, user *User, refresh string) {
	access, exp, err := h.tokens.Issue(user.ID)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if refresh == "" {
		refresh, err = h.store.IssueRefresh(r.Context(), user.ID)
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
	}
	httpx.JSON(w, status, tokenResponse{
		User: user, TokenType: "Bearer", AccessToken: access, ExpiresAt: exp, RefreshToken: refresh,
	})
}

func normalizeEmail(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	addr, err := mail.ParseAddress(raw)
	if err != nil || addr.Address != raw || len(raw) > 254 {
		return "", errors.New("invalid email address")
	}
	return strings.ToLower(raw), nil
}

// ipLimiter is a per-client-IP token bucket. Entries idle for 10 minutes are
// swept lazily so memory stays bounded.
type ipLimiter struct {
	mu        sync.Mutex
	every     rate.Limit
	burst     int
	clients   map[string]*limiterEntry
	lastSweep time.Time
}

type limiterEntry struct {
	lim  *rate.Limiter
	seen time.Time
}

func newIPLimiter(every rate.Limit, burst int) *ipLimiter {
	return &ipLimiter{every: every, burst: burst, clients: map[string]*limiterEntry{}, lastSweep: time.Now()}
}

func (l *ipLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.lastSweep) > time.Minute {
		for k, e := range l.clients {
			if now.Sub(e.seen) > 10*time.Minute {
				delete(l.clients, k)
			}
		}
		l.lastSweep = now
	}
	e, ok := l.clients[ip]
	if !ok {
		e = &limiterEntry{lim: rate.NewLimiter(l.every, l.burst)}
		l.clients[ip] = e
	}
	e.seen = now
	return e.lim.Allow()
}

func (l *ipLimiter) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			ip = r.RemoteAddr
		}
		// An IPv6 subscriber gets a whole /64, so count that as one client.
		if a, err := netip.ParseAddr(ip); err == nil && a.Is6() && !a.Is4In6() {
			if p, err := a.Prefix(64); err == nil {
				ip = p.String()
			}
		}
		if !l.allow(ip) {
			w.Header().Set("Retry-After", "3")
			httpx.Error(w, http.StatusTooManyRequests, "too many requests, slow down")
			return
		}
		next.ServeHTTP(w, r)
	})
}
