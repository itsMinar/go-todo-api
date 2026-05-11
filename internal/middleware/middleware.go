package middleware

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"todo-api/internal/auth"
	"todo-api/internal/model"
)

// contextKey is an unexported type for context keys in this package.
type contextKey int

const (
	claimsKey contextKey = iota
)

// GetClaims extracts JWT claims from the request context.
func GetClaims(r *http.Request) *auth.Claims {
	c, _ := r.Context().Value(claimsKey).(*auth.Claims)
	return c
}

// ---- Auth middleware ----

type TokenValidator interface {
	ValidateAccessToken(token string) (*auth.Claims, error)
}

// Authenticate validates the Bearer token and injects claims into context.
func Authenticate(validator TokenValidator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				writeError(w, http.StatusUnauthorized, "missing Authorization header", nil)
				return
			}
			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
				writeError(w, http.StatusUnauthorized, "invalid Authorization format; use 'Bearer <token>'", nil)
				return
			}

			claims, err := validator.ValidateAccessToken(parts[1])
			if err != nil {
				writeError(w, http.StatusUnauthorized, "invalid or expired token", nil)
				return
			}

			ctx := context.WithValue(r.Context(), claimsKey, claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// ---- Logging middleware ----

type responseWriter struct {
	http.ResponseWriter
	status int
	size   int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *responseWriter) Write(b []byte) (int, error) {
	n, err := rw.ResponseWriter.Write(b)
	rw.size += n
	return n, err
}

// Logger logs each request with method, path, status, latency and size.
func Logger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rw := &responseWriter{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rw, r)
			logger.Info("request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", rw.status,
				"latency", time.Since(start).String(),
				"size", rw.size,
				"remote", r.RemoteAddr,
			)
		})
	}
}

// ---- Recovery middleware ----

// Recovery catches panics and returns a 500 response.
func Recovery(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					logger.Error("panic recovered",
						"error", fmt.Sprintf("%v", rec),
						"stack", string(debug.Stack()),
					)
					writeError(w, http.StatusInternalServerError, "internal server error", nil)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// ---- CORS middleware ----

// CORS adds permissive CORS headers (configure as needed).
func CORS(allowedOrigins []string) func(http.Handler) http.Handler {
	origins := make(map[string]bool, len(allowedOrigins))
	for _, o := range allowedOrigins {
		origins[o] = true
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origins["*"] || origins[origin] {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization,Content-Type")
			w.Header().Set("Access-Control-Max-Age", "86400")

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ---- Rate limiter middleware ----

type visitor struct {
	count       int
	windowStart time.Time
	mu          sync.Mutex
}

type RateLimiter struct {
	visitors   map[string]*visitor
	mu         sync.Mutex
	rps        int           // max requests per window
	window     time.Duration // window size
	cleanEvery time.Duration
	lastClean  time.Time
}

func NewRateLimiter(rps int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		visitors:   make(map[string]*visitor),
		rps:        rps,
		window:     window,
		cleanEvery: 5 * time.Minute,
		lastClean:  time.Now(),
	}
}

func (rl *RateLimiter) Middleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := strings.Split(r.RemoteAddr, ":")[0]

			rl.mu.Lock()
			if time.Since(rl.lastClean) > rl.cleanEvery {
				rl.cleanup()
			}
			v, ok := rl.visitors[ip]
			if !ok {
				v = &visitor{windowStart: time.Now()}
				rl.visitors[ip] = v
			}
			rl.mu.Unlock()

			v.mu.Lock()
			defer v.mu.Unlock()

			if time.Since(v.windowStart) > rl.window {
				v.count = 0
				v.windowStart = time.Now()
			}
			v.count++

			w.Header().Set("X-RateLimit-Limit", fmt.Sprintf("%d", rl.rps))
			w.Header().Set("X-RateLimit-Remaining", fmt.Sprintf("%d", max(0, rl.rps-v.count)))

			if v.count > rl.rps {
				w.Header().Set("Retry-After", fmt.Sprintf("%.0f", rl.window.Seconds()))
				writeError(w, http.StatusTooManyRequests, "rate limit exceeded", nil)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (rl *RateLimiter) cleanup() {
	cutoff := time.Now().Add(-rl.window)
	for ip, v := range rl.visitors {
		v.mu.Lock()
		if v.windowStart.Before(cutoff) {
			delete(rl.visitors, ip)
		}
		v.mu.Unlock()
	}
	rl.lastClean = time.Now()
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// ---- JSON helpers ----

func writeError(w http.ResponseWriter, status int, msg string, details map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	resp := model.ErrorResponse{Error: msg, Details: details}
	json.NewEncoder(w).Encode(resp) //nolint:errcheck
}
