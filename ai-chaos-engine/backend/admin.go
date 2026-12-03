package main

import (
	"encoding/json"
	"net/http"
	"time"
)

// NewAdmin builds the control-plane API used by the React dashboard.
func NewAdmin(store *Store) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/rules", func(w http.ResponseWriter, r *http.Request) {
		rules, _, _ := store.Get(r.Context())
		writeJSON(w, http.StatusOK, rules)
	})

	// Hot reload: write to Redis and the very next proxied request sees it.
	mux.HandleFunc("PUT /api/rules", func(w http.ResponseWriter, r *http.Request) {
		var rules Rules
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&rules); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
			return
		}
		rules.Sanitize()
		start := time.Now()
		if err := store.Set(r.Context(), rules); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "redis write failed"})
			return
		}
		w.Header().Set("X-Write-Us", itoa(time.Since(start).Microseconds()))
		writeJSON(w, http.StatusOK, rules)
	})

	mux.HandleFunc("GET /api/stats", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"redis_ok": store.Ping(r.Context()),
			"counters": store.Counters(r.Context()),
			"lookup":   store.Latency(),
		})
	})

	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, store.Events(r.Context()))
	})

	mux.HandleFunc("POST /api/reset", func(w http.ResponseWriter, r *http.Request) {
		if err := store.Reset(r.Context()); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "redis unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, DefaultRules())
	})

	return cors(mux)
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setCORS(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
