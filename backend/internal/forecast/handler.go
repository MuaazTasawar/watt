package forecast

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/MuaazTasawar/watt/backend/internal/home"
	"github.com/MuaazTasawar/watt/backend/internal/httpx"
)

const (
	staleAfter       = 90 * time.Minute
	refreshMinPeriod = 2 * time.Minute
)

// Handler serves per-home forecast routes (mounted under /homes/{homeID}).
type Handler struct {
	svc   *Service
	store *Store
}

func NewHandler(svc *Service, store *Store) *Handler { return &Handler{svc: svc, store: store} }

// Mount adds the routes to a /homes/{homeID} router.
func (h *Handler) Mount(r chi.Router) {
	r.Get("/forecast", h.get)
	r.Post("/forecast/refresh", h.refresh)
	r.Get("/forecast/accuracy", h.accuracy)
}

type response struct {
	*Forecast
	Stale bool `json:"stale"`
}

// get returns the latest forecast, generating one if none exists or it is
// stale. If generation fails (e.g. weather API down) a stale forecast is
// still served, flagged as such, rather than failing the request.
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	hm := home.FromContext(r.Context())
	latest, err := h.store.Latest(r.Context(), hm.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		httpx.Fail(w, r, err)
		return
	}
	if latest != nil && time.Since(latest.GeneratedAt) < staleAfter {
		httpx.JSON(w, http.StatusOK, response{Forecast: latest})
		return
	}
	fresh, genErr := h.svc.Generate(r.Context(), hm)
	if genErr == nil {
		httpx.JSON(w, http.StatusOK, response{Forecast: fresh})
		return
	}
	httpx.LoggerFrom(r.Context()).Warn("forecast generation failed", "err", genErr)
	if latest != nil {
		httpx.JSON(w, http.StatusOK, response{Forecast: latest, Stale: true})
		return
	}
	httpx.Error(w, http.StatusServiceUnavailable, "forecast unavailable: "+genErr.Error())
}

func (h *Handler) refresh(w http.ResponseWriter, r *http.Request) {
	hm := home.FromContext(r.Context())
	if latest, err := h.store.Latest(r.Context(), hm.ID); err == nil && time.Since(latest.GeneratedAt) < refreshMinPeriod {
		httpx.JSON(w, http.StatusOK, response{Forecast: latest})
		return
	}
	f, err := h.svc.Generate(r.Context(), hm)
	if err != nil {
		httpx.Error(w, http.StatusServiceUnavailable, "forecast generation failed: "+err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, response{Forecast: f})
}

// accuracy: GET /forecast/accuracy?days=7 (1-7)
func (h *Handler) accuracy(w http.ResponseWriter, r *http.Request) {
	days := 7
	if v := r.URL.Query().Get("days"); v != "" {
		d, err := strconv.Atoi(v)
		if err != nil || d < 1 || d > 7 {
			httpx.Fail(w, r, httpx.BadRequest("days must be an integer from 1 to 7"))
			return
		}
		days = d
	}
	acc, err := h.svc.Accuracy(r.Context(), home.FromContext(r.Context()), days)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, acc)
}
