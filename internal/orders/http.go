package orders

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// Handler exposes the Order Service REST API (FR-1, FR-2):
//   - POST   /v1/orders       (requires X-Customer-ID and Idempotency-Key)
//   - GET    /v1/orders/{id}  (requires X-Customer-ID)
//   - DELETE /v1/orders/{id}  (requires X-Customer-ID)
//   - GET    /healthz
type Handler struct {
	svc *Service
	mux *http.ServeMux
}

func NewHandler(svc *Service) *Handler {
	h := &Handler{svc: svc, mux: http.NewServeMux()}
	h.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	h.mux.HandleFunc("POST /v1/orders", h.handleCreateOrder)
	h.mux.HandleFunc("GET /v1/orders/{id}", h.handleGetOrder)
	h.mux.HandleFunc("DELETE /v1/orders/{id}", h.handleCancelOrder)
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) handleCreateOrder(w http.ResponseWriter, r *http.Request) {
	customerID := strings.TrimSpace(r.Header.Get("X-Customer-ID"))
	if customerID == "" {
		writeError(w, http.StatusBadRequest, "missing X-Customer-ID header")
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idemKey == "" {
		writeError(w, http.StatusBadRequest, "missing Idempotency-Key header")
		return
	}

	var req CreateOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	ord, replayed, err := h.svc.CreateOrder(r.Context(), customerID, idemKey, req)
	switch {
	case err == nil:
		if replayed {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		writeJSON(w, http.StatusCreated, ord)
	case errors.Is(err, ErrInvalidOrder):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrIdempotencyInFlight):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrIdempotencyMismatch):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}

func (h *Handler) handleGetOrder(w http.ResponseWriter, r *http.Request) {
	customerID := strings.TrimSpace(r.Header.Get("X-Customer-ID"))
	if customerID == "" {
		writeError(w, http.StatusBadRequest, "missing X-Customer-ID header")
		return
	}
	ord, err := h.svc.GetOrder(r.Context(), customerID, r.PathValue("id"))
	if errors.Is(err, ErrOrderNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ord)
}

func (h *Handler) handleCancelOrder(w http.ResponseWriter, r *http.Request) {
	customerID := strings.TrimSpace(r.Header.Get("X-Customer-ID"))
	if customerID == "" {
		writeError(w, http.StatusBadRequest, "missing X-Customer-ID header")
		return
	}
	ord, err := h.svc.CancelOrder(r.Context(), customerID, r.PathValue("id"))
	if errors.Is(err, ErrOrderNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ord)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
