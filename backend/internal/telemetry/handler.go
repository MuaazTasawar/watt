package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/MuaazTasawar/watt/backend/internal/home"
	"github.com/MuaazTasawar/watt/backend/internal/httpx"
	"github.com/MuaazTasawar/watt/backend/internal/metrics"
)

const maxBuckets = 2000

// Handler serves per-home telemetry routes (mounted under /homes/{homeID}).
type Handler struct {
	store *Store
	hub   *Hub
}

func NewHandler(store *Store, hub *Hub) *Handler { return &Handler{store: store, hub: hub} }

// Mount adds the routes to a /homes/{homeID} router.
func (h *Handler) Mount(r chi.Router) {
	r.Get("/telemetry", h.rangeQuery)
	r.Get("/telemetry/latest", h.latest)
	r.Get("/telemetry/energy", h.energy)
	r.Get("/device", h.device)
	r.Get("/live", h.live)
}

func (h *Handler) latest(w http.ResponseWriter, r *http.Request) {
	hm := home.FromContext(r.Context())
	s, err := h.store.Latest(r.Context(), hm.ID)
	if errors.Is(err, ErrNoData) {
		httpx.Fail(w, r, httpx.NotFound("no telemetry received yet: is the edge agent running?"))
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, s)
}

func (h *Handler) device(w http.ResponseWriter, r *http.Request) {
	st, err := h.store.Status(r.Context(), home.FromContext(r.Context()).ID)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, st)
}

// rangeQuery: GET /telemetry?from=RFC3339&to=RFC3339&bucket=5m
// Defaults: last 24h, bucket chosen to give ~288 points.
func (h *Handler) rangeQuery(w http.ResponseWriter, r *http.Request) {
	from, to, err := parseWindow(r, 24*time.Hour)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	bucket := to.Sub(from) / 288
	if raw := r.URL.Query().Get("bucket"); raw != "" {
		if bucket, err = time.ParseDuration(raw); err != nil || bucket <= 0 {
			httpx.Fail(w, r, httpx.BadRequest("bucket must be a positive duration like 5m or 1h"))
			return
		}
	}
	bucket = max(bucket.Truncate(time.Second), 10*time.Second)
	if to.Sub(from)/bucket > maxBuckets {
		httpx.Fail(w, r, httpx.BadRequest("too many buckets: widen bucket or narrow the range"))
		return
	}
	pts, err := h.store.Range(r.Context(), home.FromContext(r.Context()).ID, from, to, bucket)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"from": from, "to": to, "bucket_seconds": int(bucket.Seconds()), "points": pts,
	})
}

// energy: GET /telemetry/energy?from=&to=  (default: since local midnight)
func (h *Handler) energy(w http.ResponseWriter, r *http.Request) {
	hm := home.FromContext(r.Context())
	now := time.Now().In(hm.Location())
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	from, to, err := parseWindow(r, max(now.Sub(midnight), time.Minute))
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	e, err := h.store.Energy(r.Context(), hm.ID, from, to)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, e)
}

// live upgrades to a WebSocket and streams samples as they arrive.
// Browsers can't set headers on upgrades, so auth may use ?access_token=.
func (h *Handler) live(w http.ResponseWriter, r *http.Request) {
	hm := home.FromContext(r.Context())
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Auth is a bearer token, not a cookie, so cross-origin pages cannot
		// ride on the user's session; origin checks add nothing here.
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	metrics.LiveConnections.Inc()
	defer metrics.LiveConnections.Dec()

	ctx := conn.CloseRead(r.Context()) // we never read; this handles pings/close
	ch, unsubscribe := h.hub.Subscribe(hm.ID)
	defer unsubscribe()

	if s, err := h.store.Latest(ctx, hm.ID); err == nil {
		if msg, err := json.Marshal(s); err == nil {
			if writeMsg(ctx, conn, msg) != nil {
				return
			}
		}
	}

	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			conn.Close(websocket.StatusNormalClosure, "")
			return
		case msg := <-ch:
			if writeMsg(ctx, conn, msg) != nil {
				return
			}
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

func writeMsg(ctx context.Context, c *websocket.Conn, msg []byte) error {
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return c.Write(wctx, websocket.MessageText, msg)
}

// parseWindow reads ?from= and ?to= (RFC3339). Missing to = now; missing
// from = to - def. The window is capped at 400 days.
func parseWindow(r *http.Request, def time.Duration) (time.Time, time.Time, error) {
	q := r.URL.Query()
	to := time.Now()
	if v := q.Get("to"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return time.Time{}, time.Time{}, httpx.BadRequest("to must be RFC3339")
		}
		to = t
	}
	from := to.Add(-def)
	if v := q.Get("from"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return time.Time{}, time.Time{}, httpx.BadRequest("from must be RFC3339")
		}
		from = t
	}
	if !from.Before(to) {
		return time.Time{}, time.Time{}, httpx.BadRequest("from must be before to")
	}
	if to.Sub(from) > 400*24*time.Hour {
		return time.Time{}, time.Time{}, httpx.BadRequest("window too large (max 400 days)")
	}
	return from, to, nil
}
