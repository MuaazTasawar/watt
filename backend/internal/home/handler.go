package home

import (
	"encoding/hex"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/MuaazTasawar/watt/backend/internal/auth"
	"github.com/MuaazTasawar/watt/backend/internal/httpx"
)

// Handler serves /homes. Mount it behind auth.Require.
type Handler struct{ store *Store }

func NewHandler(store *Store) *Handler { return &Handler{store: store} }

// Routes returns the /homes router. Each sub function is mounted inside
// /homes/{homeID} after the ownership check, so feature packages (telemetry,
// forecasts, plans...) can add per-home routes and read home.FromContext.
func (h *Handler) Routes(sub ...func(chi.Router)) chi.Router {
	r := chi.NewRouter()
	r.Get("/", h.list)
	r.Post("/", h.create)
	r.Route("/{homeID}", func(r chi.Router) {
		r.Use(h.requireOwned)
		r.Get("/", h.get)
		r.Put("/", h.update)
		r.Delete("/", h.delete)
		r.Post("/device-secret/rotate", h.rotateSecret)
		for _, mount := range sub {
			mount(r)
		}
	})
	return r
}

// requireOwned loads {homeID} and 404s unless it belongs to the caller.
// A foreign home is reported as "not found" so IDs cannot be probed.
func (h *Handler) requireOwned(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "homeID")
		if _, err := uuid.Parse(id); err != nil {
			httpx.Fail(w, r, httpx.NotFound("home not found"))
			return
		}
		hm, err := h.store.Get(r.Context(), id)
		if errors.Is(err, ErrNotFound) || (err == nil && hm.OwnerID != auth.UserID(r.Context())) {
			httpx.Fail(w, r, httpx.NotFound("home not found"))
			return
		}
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(WithHome(r.Context(), hm)))
	})
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	homes, err := h.store.ListByOwner(r.Context(), auth.UserID(r.Context()))
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, homes)
}

// withSecret is returned only on create/rotate: the device secret is shown
// once and must be copied into the edge agent's config.
type withSecret struct {
	*Home
	DeviceSecret string `json:"device_secret"`
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var spec Spec
	if err := httpx.Decode(w, r, &spec); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	hm, err := spec.normalize()
	if err != nil {
		httpx.Fail(w, r, httpx.BadRequest(err.Error()))
		return
	}
	created, secret, err := h.store.Create(r.Context(), auth.UserID(r.Context()), hm)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, withSecret{Home: created, DeviceSecret: hex.EncodeToString(secret)})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, FromContext(r.Context()))
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	var spec Spec
	if err := httpx.Decode(w, r, &spec); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	hm, err := spec.normalize()
	if err != nil {
		httpx.Fail(w, r, httpx.BadRequest(err.Error()))
		return
	}
	updated, err := h.store.Update(r.Context(), FromContext(r.Context()).ID, hm)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, updated)
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Delete(r.Context(), FromContext(r.Context()).ID); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) rotateSecret(w http.ResponseWriter, r *http.Request) {
	hm := FromContext(r.Context())
	secret, err := h.store.RotateSecret(r.Context(), hm.ID)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, withSecret{Home: hm, DeviceSecret: hex.EncodeToString(secret)})
}
