package tunnels

import (
	"encoding/json"
	"github.com/myngrok/backend/internal/auth"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type HTTPHandler struct {
	service  *Service
	auth     *auth.Service
	registry *Registry
}

// NewHTTPHandler serves tunnel listing, stats and threshold updates. registry
// may be nil; threshold changes then reach open tunnels on their next reopen.
func NewHTTPHandler(service *Service, authenticator *auth.Service, registry *Registry) *HTTPHandler {
	return &HTTPHandler{service, authenticator, registry}
}
func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, err := h.auth.UserFromAccessToken(r.Context(), strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")))
	if err != nil {
		writeError(w, 401, "UNAUTHORIZED", "Authentication required")
		return
	}
	if r.URL.Path != "/api/v1/tunnels" {
		h.serveTunnel(w, r, user)
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, 404, "NOT_FOUND", "Route not found")
		return
	}
	items, err := h.service.List(r.Context(), user.ID)
	if err != nil {
		writeError(w, 500, "INTERNAL_ERROR", "Unable to load tunnels")
		return
	}
	writeData(w, 200, items)
}

// serveTunnel handles /api/v1/tunnels/{id}/stats (GET) and /api/v1/tunnels/{id} (PATCH).
func (h *HTTPHandler) serveTunnel(w http.ResponseWriter, r *http.Request, user auth.User) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/tunnels/"), "/")
	switch {
	case len(parts) == 2 && parts[0] != "" && parts[1] == "stats" && r.Method == http.MethodGet:
		h.stats(w, r, user, parts[0])
	case len(parts) == 1 && parts[0] != "" && r.Method == http.MethodPatch:
		h.setThreshold(w, r, user, parts[0])
	default:
		writeError(w, 404, "NOT_FOUND", "Route not found")
	}
}

func (h *HTTPHandler) stats(w http.ResponseWriter, r *http.Request, user auth.User, tunnelID string) {
	stats, found, err := h.service.Stats(r.Context(), user.ID, tunnelID, time.Now())
	if err != nil {
		writeError(w, 500, "INTERNAL_ERROR", "Unable to load tunnel stats")
		return
	}
	if !found {
		writeError(w, 404, "NOT_FOUND", "Tunnel not found")
		return
	}
	writeData(w, 200, stats)
}

func (h *HTTPHandler) setThreshold(w http.ResponseWriter, r *http.Request, user auth.User, tunnelID string) {
	var in struct {
		// Raw JSON so strings ("5") and fractions (1.5) are rejected, not coerced.
		ActiveThresholdBytes json.RawMessage `json:"activeThresholdBytes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeError(w, 400, "INVALID_JSON", "Request body must be valid JSON")
		return
	}
	bytes, err := strconv.ParseInt(string(in.ActiveThresholdBytes), 10, 64)
	if err != nil || bytes < 1 || bytes > MaxActiveThresholdBytes {
		writeError(w, 400, "INVALID_THRESHOLD", "activeThresholdBytes must be between 1 and 34359738368")
		return
	}
	tunnel, found, err := h.service.SetThreshold(r.Context(), user.ID, tunnelID, bytes)
	if err != nil {
		writeError(w, 500, "INTERNAL_ERROR", "Unable to update tunnel")
		return
	}
	if !found {
		writeError(w, 404, "NOT_FOUND", "Tunnel not found")
		return
	}
	if h.registry != nil {
		h.registry.SetThreshold(tunnel.ID, tunnel.ActiveThresholdBytes)
	}
	writeData(w, 200, tunnel)
}

func writeData(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}
func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
}
