package plan

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/MuaazTasawar/watt/backend/internal/home"
	"github.com/MuaazTasawar/watt/backend/internal/httpx"
)

const planMaxAge = 30 * time.Minute

// Handler serves per-home plan, control and savings routes.
type Handler struct {
	svc   *Service
	store *Store
}

func NewHandler(svc *Service, store *Store) *Handler { return &Handler{svc: svc, store: store} }

// Mount adds the routes to a /homes/{homeID} router.
func (h *Handler) Mount(r chi.Router) {
	r.Get("/settings", h.getSettings)
	r.Put("/settings", h.putSettings)
	r.Get("/plan", h.getPlan)
	r.Post("/plan/run", h.runPlan)
	r.Get("/commands", h.commands)
	r.Get("/savings", h.savings)
}

func (h *Handler) getSettings(w http.ResponseWriter, r *http.Request) {
	st, err := h.store.Settings(r.Context(), home.FromContext(r.Context()).ID)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, st)
}

// putSettings applies a partial update: fields left out keep their values.
// Turning autopilot off immediately hands the inverter back to self-use.
func (h *Handler) putSettings(w http.ResponseWriter, r *http.Request) {
	hm := home.FromContext(r.Context())
	current, err := h.store.Settings(r.Context(), hm.ID)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	next := current
	if err := httpx.Decode(w, r, &next); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	next.Currency, next.UpdatedAt = Currency, nil
	if err := next.Tariff.Validate(); err != nil {
		httpx.Fail(w, r, httpx.BadRequest(err.Error()))
		return
	}
	if next.OutageCostRate < 0 || next.OutageCostRate > 10000 || next.BatteryWearRate < 0 || next.BatteryWearRate > 1000 {
		httpx.Fail(w, r, httpx.BadRequest("outage_cost_rate must be 0-10000 and battery_wear_rate 0-1000"))
		return
	}
	if next.Autopilot && !hm.HasBattery() {
		httpx.Fail(w, r, httpx.BadRequest("autopilot needs a battery: set battery_kwh on the home first"))
		return
	}
	saved, err := h.store.SaveSettings(r.Context(), hm.ID, next)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if current.Autopilot && !saved.Autopilot {
		if _, err := h.svc.ReleaseControl(r.Context(), hm); err != nil {
			httpx.LoggerFrom(r.Context()).Warn("release control failed", "err", err)
		}
	}
	if !current.Autopilot && saved.Autopilot {
		if _, _, err := h.svc.Run(r.Context(), hm, true); err != nil {
			httpx.LoggerFrom(r.Context()).Warn("initial autopilot run failed", "err", err)
		}
	}
	httpx.JSON(w, http.StatusOK, saved)
}

func (h *Handler) getPlan(w http.ResponseWriter, r *http.Request) {
	hm := home.FromContext(r.Context())
	p, err := h.store.LatestPlan(r.Context(), hm.ID)
	if err == nil && time.Since(p.CreatedAt) < planMaxAge {
		httpx.JSON(w, http.StatusOK, p)
		return
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		httpx.Fail(w, r, err)
		return
	}
	fresh, _, err := h.svc.Run(r.Context(), hm, false)
	if err != nil {
		httpx.Error(w, http.StatusServiceUnavailable, "could not build a plan: "+err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, fresh)
}

// runPlan re-plans now and, when autopilot is on, dispatches the first step.
func (h *Handler) runPlan(w http.ResponseWriter, r *http.Request) {
	p, cmd, err := h.svc.Run(r.Context(), home.FromContext(r.Context()), true)
	if err != nil && p == nil {
		httpx.Error(w, http.StatusServiceUnavailable, "could not build a plan: "+err.Error())
		return
	}
	resp := map[string]any{"plan": p, "command": cmd}
	if err != nil {
		resp["dispatch_error"] = err.Error()
	}
	httpx.JSON(w, http.StatusOK, resp)
}

func (h *Handler) commands(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			httpx.Fail(w, r, httpx.BadRequest("limit must be 1-200"))
			return
		}
		limit = n
	}
	cmds, err := h.store.Commands(r.Context(), home.FromContext(r.Context()).ID, limit)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, cmds)
}

func (h *Handler) savings(w http.ResponseWriter, r *http.Request) {
	days := 30
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 366 {
			httpx.Fail(w, r, httpx.BadRequest("days must be 1-366"))
			return
		}
		days = n
	}
	rep, err := h.svc.Savings(r.Context(), home.FromContext(r.Context()), days)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, rep)
}
