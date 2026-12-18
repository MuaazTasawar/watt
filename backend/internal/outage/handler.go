package outage

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/MuaazTasawar/watt/backend/internal/home"
	"github.com/MuaazTasawar/watt/backend/internal/httpx"
)

// Handler serves per-home outage routes (mounted under /homes/{homeID}).
type Handler struct {
	svc   *Service
	store *Store
}

func NewHandler(svc *Service, store *Store) *Handler { return &Handler{svc: svc, store: store} }

// Mount adds the routes to a /homes/{homeID} router.
func (h *Handler) Mount(r chi.Router) {
	r.Get("/outages", h.history)
	r.Get("/outages/forecast", h.forecast)
	r.Get("/outages/area", h.area)
	r.Post("/outages/report", h.report)
}

func parseDays(r *http.Request, def, maxDays int) (int, error) {
	v := r.URL.Query().Get("days")
	if v == "" {
		return def, nil
	}
	d, err := strconv.Atoi(v)
	if err != nil || d < 1 || d > maxDays {
		return 0, httpx.BadRequest("days must be an integer from 1 to " + strconv.Itoa(maxDays))
	}
	return d, nil
}

// history: GET /outages?days=7 — this home's own outages.
func (h *Handler) history(w http.ResponseWriter, r *http.Request) {
	days, err := parseDays(r, 7, 90)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	hm := home.FromContext(r.Context())
	events, err := h.store.HomeEvents(r.Context(), hm.ID, time.Now().Add(-time.Duration(days)*24*time.Hour))
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var totalMin float64
	for _, e := range events {
		if e.DurationMin != nil {
			totalMin += *e.DurationMin
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"days": days, "events": events, "count": len(events), "total_minutes": totalMin,
	})
}

// forecast: GET /outages/forecast?hours=48
func (h *Handler) forecast(w http.ResponseWriter, r *http.Request) {
	hours := 48
	if v := r.URL.Query().Get("hours"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 168 {
			httpx.Fail(w, r, httpx.BadRequest("hours must be an integer from 1 to 168"))
			return
		}
		hours = n
	}
	hm := home.FromContext(r.Context())
	out, err := h.svc.Outlook(r.Context(), hm.ID, hm.Location(), hours)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// area: GET /outages/area?days=1 — anonymised neighbourhood feed.
func (h *Handler) area(w http.ResponseWriter, r *http.Request) {
	days, err := parseDays(r, 1, 7)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	events, info, err := h.svc.AreaFeed(r.Context(), home.FromContext(r.Context()).ID,
		time.Now().Add(-time.Duration(days)*24*time.Hour))
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"area": info, "events": events})
}

// report: POST /outages/report {"status":"down"|"up"} — crowdsourced signal
// for homes without an edge device (or when it is offline).
func (h *Handler) report(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Status string `json:"status"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	hm := home.FromContext(r.Context())
	now := time.Now().UTC()
	var changed bool
	var err error
	switch in.Status {
	case "down":
		changed, err = h.store.OpenEvent(r.Context(), hm.ID, SourceReported, now)
	case "up":
		changed, err = h.store.CloseEvent(r.Context(), hm.ID, SourceReported, now)
	default:
		httpx.Fail(w, r, httpx.BadRequest(`status must be "down" or "up"`))
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"status": in.Status, "changed": changed, "at": now})
}
