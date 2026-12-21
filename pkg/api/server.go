// Package api exposes the RingMesh cluster over HTTP: JSON endpoints for
// ring administration, key routing, churn simulation and cache operations,
// Prometheus metrics, and the embedded RingScope dashboard.
package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	ring "github.com/arnavsharma990/consistent-hash-ring"
	"github.com/arnavsharma990/consistent-hash-ring/pkg/cluster"
	"github.com/arnavsharma990/consistent-hash-ring/pkg/metrics"
	"github.com/arnavsharma990/consistent-hash-ring/web"
)

// Config wires a Server.
type Config struct {
	// Cluster is the backing cluster; required.
	Cluster *cluster.Cluster
	// Registry receives metrics served at /metrics; optional.
	Registry *metrics.Registry
	// Logger receives request logs; nil disables logging.
	Logger *slog.Logger
	// Version is the build version reported by /api/v1/health.
	Version string
	// Commit is the build commit reported by /api/v1/health.
	Commit string
	// Started is the process start time; zero means now.
	Started time.Time
}

// Server implements http.Handler for the RingMesh API and dashboard.
type Server struct {
	cluster  *cluster.Cluster
	registry *metrics.Registry
	logger   *slog.Logger
	version  string
	commit   string
	started  time.Time
	handler  http.Handler
}

// New builds a Server with all routes registered.
func New(cfg Config) *Server {
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	if cfg.Started.IsZero() {
		cfg.Started = time.Now()
	}
	s := &Server{
		cluster:  cfg.Cluster,
		registry: cfg.Registry,
		logger:   cfg.Logger,
		version:  cfg.Version,
		commit:   cfg.Commit,
		started:  cfg.Started,
	}
	s.handler = s.routes()
	return s
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// Handler returns the fully wrapped handler.
func (s *Server) Handler() http.Handler { return s.handler }

// routes builds the mux and applies middleware.
func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	mux.HandleFunc("GET /api/v1/info", s.handleInfo)

	mux.HandleFunc("GET /api/v1/ring", s.handleRing)
	mux.HandleFunc("GET /api/v1/ring/points", s.handleRingPoints)
	mux.HandleFunc("POST /api/v1/ring/nodes", s.handleAddNode)
	mux.HandleFunc("PATCH /api/v1/ring/nodes/{id}", s.handlePatchNode)
	mux.HandleFunc("DELETE /api/v1/ring/nodes/{id}", s.handleRemoveNode)

	mux.HandleFunc("GET /api/v1/nodes", s.handleNodes)
	mux.HandleFunc("GET /api/v1/route", s.handleRoute)
	mux.HandleFunc("GET /api/v1/distribution", s.handleDistribution)
	mux.HandleFunc("GET /api/v1/simulate", s.handleSimulate)
	mux.HandleFunc("GET /api/v1/stats", s.handleStats)
	mux.HandleFunc("GET /api/v1/bench", s.handleBench)

	mux.HandleFunc("PUT /api/v1/cache/{key...}", s.handleCachePut)
	mux.HandleFunc("GET /api/v1/cache/{key...}", s.handleCacheGet)
	mux.HandleFunc("DELETE /api/v1/cache/{key...}", s.handleCacheDelete)

	mux.HandleFunc("GET /api/v1/export", s.handleExport)
	mux.HandleFunc("POST /api/v1/import", s.handleImport)

	mux.HandleFunc("GET /metrics", s.handleMetrics)
	mux.HandleFunc("GET /api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "unknown API endpoint")
	})

	assets, err := fs.Sub(web.Files, ".")
	if err != nil {
		panic(err) // embedded FS is always valid
	}
	mux.Handle("GET /", http.FileServer(http.FS(assets)))

	return s.recoverer(s.cors(s.requestID(s.logging(mux))))
}

/* -------------------------------------------------------------------------- */
/* Middleware                                                                  */
/* -------------------------------------------------------------------------- */

type ctxKey int

const requestIDKey ctxKey = iota

// requestID assigns each request an ID, honouring an inbound header.
func (s *Server) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if id == "" {
			var buf [8]byte
			if _, err := rand.Read(buf[:]); err == nil {
				id = hex.EncodeToString(buf[:])
			} else {
				id = strconv.FormatInt(time.Now().UnixNano(), 36)
			}
		}
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(withRequestID(r.Context(), id)))
	})
}

// statusRecorder captures the response code for logging.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Write(b []byte) (int, error) {
	if sr.status == 0 {
		sr.status = http.StatusOK
	}
	n, err := sr.ResponseWriter.Write(b)
	sr.bytes += n
	return n, err
}

// logging emits one structured line per request.
func (s *Server) logging(next http.Handler) http.Handler {
	if s.logger == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		s.logger.Info("http",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", rec.status),
			slog.Int("bytes", rec.bytes),
			slog.Duration("duration", time.Since(start)),
			slog.String("request_id", requestIDFrom(r)),
		)
	})
}

// cors allows browser clients from other origins to use the API.
func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Content-Type, X-Request-Id")
		h.Set("Access-Control-Max-Age", "600")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// recoverer turns panics into JSON 500s.
func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if s.logger != nil {
					s.logger.Error("panic", slog.Any("panic", rec), slog.String("path", r.URL.Path))
				}
				writeError(w, http.StatusInternalServerError, "internal", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

/* -------------------------------------------------------------------------- */
/* Handlers                                                                    */
/* -------------------------------------------------------------------------- */

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": s.version,
		"commit":  s.commit,
		"uptime":  time.Since(s.started).Round(time.Second).String(),
		"mode":    "live",
	})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	cfg := s.cluster.Config()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":           s.version,
		"commit":            s.commit,
		"started":           s.started,
		"uptimeSeconds":     time.Since(s.started).Seconds(),
		"replicas":          cfg.Replicas,
		"replicationFactor": cfg.ReplicationFactor,
		"nodeCapacity":      cfg.NodeCapacity,
		"loadFactor":        cfg.LoadFactor,
	})
}

func (s *Server) handleRing(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"config": s.cluster.Ring().Config(),
		"nodes":  s.cluster.Nodes(),
	})
}

// PointView is one virtual node in a UI-friendly form. Fraction is the
// position on the ring in [0, 1).
type PointView struct {
	Node     string  `json:"node"`
	Fraction float64 `json:"fraction"`
	Index    int     `json:"index"`
}

func pointsView(pts []ring.VnodePoint) []PointView {
	out := make([]PointView, len(pts))
	for i, p := range pts {
		out[i] = PointView{Node: p.Node, Fraction: fractionOf(p.Hash), Index: p.Index}
	}
	return out
}

// fractionOf maps a 64-bit hash onto [0, 1) without overflow.
func fractionOf(h uint64) float64 { return ring.HashFraction(h) }

func ringView(r *ring.Ring) RingView {
	return RingView{
		Nodes:        r.Nodes(),
		Points:       pointsView(r.Points()),
		Distribution: r.ArcDistribution(),
	}
}

func (s *Server) handleRingPoints(w http.ResponseWriter, r *http.Request) {
	pts := pointsView(s.cluster.Ring().Points())
	writeJSON(w, http.StatusOK, map[string]any{
		"points": pts,
		"vnodes": len(pts),
	})
}

type addNodeRequest struct {
	ID     string `json:"id"`
	Zone   string `json:"zone"`
	Weight int    `json:"weight"`
}

func (s *Server) handleAddNode(w http.ResponseWriter, r *http.Request) {
	var req addNodeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := s.cluster.AddNode(req.ID, req.Zone, req.Weight); err != nil {
		writeClusterError(w, err)
		return
	}
	info, _ := s.cluster.Node(req.ID)
	writeJSON(w, http.StatusCreated, info)
}

type patchNodeRequest struct {
	Weight *int            `json:"weight"`
	Status *cluster.Status `json:"status"`
}

func (s *Server) handlePatchNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req patchNodeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if req.Weight == nil && req.Status == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "provide weight or status")
		return
	}
	if req.Weight != nil {
		if err := s.cluster.SetWeight(id, *req.Weight); err != nil {
			writeClusterError(w, err)
			return
		}
	}
	if req.Status != nil {
		if err := s.cluster.SetStatus(id, *req.Status); err != nil {
			writeClusterError(w, err)
			return
		}
	}
	info, _ := s.cluster.Node(id)
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleRemoveNode(w http.ResponseWriter, r *http.Request) {
	if err := s.cluster.RemoveNode(r.PathValue("id")); err != nil {
		writeClusterError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleNodes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.cluster.Nodes())
}

func (s *Server) handleRoute(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	if key == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "key is required")
		return
	}
	n, err := intParam(r, "n", 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.cluster.RouteN(key, n))
}

func (s *Server) handleDistribution(w http.ResponseWriter, r *http.Request) {
	samples, err := intParam(r, "samples", 10000)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	samples = clampInt(samples, 1, 1_000_000)
	writeJSON(w, http.StatusOK, s.cluster.Ring().SampleDistribution(samples))
}

// RingView is a ring plus its exact arc distribution, used by the
// simulation explorer.
type RingView struct {
	Nodes        []string          `json:"nodes"`
	Points       []PointView       `json:"points"`
	Distribution ring.Distribution `json:"distribution"`
}

// Simulation is the result of applying a hypothetical ring mutation.
type Simulation struct {
	Mode   string           `json:"mode"`
	Node   string           `json:"node"`
	Weight int              `json:"weight"`
	Keys   int              `json:"keys"`
	Churn  ring.ChurnReport `json:"churn"`
	Before RingView         `json:"before"`
	After  RingView         `json:"after"`
}

func (s *Server) handleSimulate(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mode := q.Get("mode")
	if mode == "" {
		mode = "add"
	}
	node := q.Get("node")
	if node == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "node is required")
		return
	}
	weight, err := intParam(r, "weight", 1)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	keys, err := intParam(r, "keys", 50000)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	weight = clampInt(weight, 1, 1000)
	keys = clampInt(keys, 100, 1_000_000)

	before := s.cluster.Ring().Clone()
	after := before.Clone()
	switch mode {
	case "add":
		if before.HasNode(node) {
			writeError(w, http.StatusConflict, "conflict", "node already exists on the ring")
			return
		}
		after.AddWeightedNode(node, weight)
	case "remove":
		if !before.HasNode(node) {
			writeError(w, http.StatusNotFound, "not_found", "node is not on the ring")
			return
		}
		after.RemoveNode(node)
	default:
		writeError(w, http.StatusBadRequest, "invalid_request", "mode must be add or remove")
		return
	}

	keyList := make([]string, keys)
	for i := range keyList {
		keyList[i] = "simulation:" + strconv.Itoa(i)
	}
	writeJSON(w, http.StatusOK, Simulation{
		Mode:   mode,
		Node:   node,
		Weight: weight,
		Keys:   keys,
		Churn:  ring.MeasureChurn(before, after, keyList),
		Before: ringView(before),
		After:  ringView(after),
	})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.cluster.Stats())
}

func (s *Server) handleBench(w http.ResponseWriter, r *http.Request) {
	iters, err := intParam(r, "iters", 1_000_000)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	iters = clampInt(iters, 1000, 50_000_000)

	ringObj := s.cluster.Ring()
	key := "benchmark:key:" + strconv.Itoa(iters)
	start := time.Now()
	for i := 0; i < iters; i++ {
		ringObj.Get(key)
	}
	elapsed := time.Since(start)
	nsPerOp := float64(elapsed.Nanoseconds()) / float64(iters)
	writeJSON(w, http.StatusOK, map[string]any{
		"iters":     iters,
		"duration":  elapsed.String(),
		"nsPerOp":   nsPerOp,
		"opsPerSec": 1e9 / math.Max(nsPerOp, 0.0001),
	})
}

func (s *Server) handleCachePut(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if key == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "key is required")
		return
	}
	var body struct {
		Value string `json:"value"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	route := s.cluster.Put(key, body.Value)
	writeJSON(w, http.StatusOK, map[string]any{"stored": true, "route": route})
}

func (s *Server) handleCacheGet(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if key == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "key is required")
		return
	}
	res := s.cluster.Get(key)
	status := http.StatusOK
	if !res.Found {
		status = http.StatusNotFound
	}
	writeJSON(w, status, res)
}

func (s *Server) handleCacheDelete(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if key == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "key is required")
		return
	}
	route, deleted := s.cluster.Delete(key)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted, "route": route})
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Disposition", `attachment; filename="ring-snapshot.json"`)
	writeJSON(w, http.StatusOK, s.cluster.Snapshot())
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	var snap cluster.Snapshot
	if err := decodeJSON(w, r, &snap); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := s.cluster.Restore(snap); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_snapshot", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"restored": true, "nodes": len(snap.Nodes)})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	if s.registry == nil {
		fmt.Fprintln(w, "# no metrics registry configured")
		return
	}
	s.registry.WritePrometheus(w)
}

/* -------------------------------------------------------------------------- */
/* Helpers                                                                     */
/* -------------------------------------------------------------------------- */

const maxBodyBytes = 1 << 20 // 1 MiB

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// The header is already sent; nothing useful left to do.
		_ = err
	}
}

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	var body errorBody
	body.Error.Code = code
	body.Error.Message = message
	writeJSON(w, status, body)
}

func writeClusterError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, cluster.ErrNodeExists):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, cluster.ErrNodeNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, cluster.ErrInvalidNode):
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

func intParam(r *http.Request, name string, def int) (int, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", name)
	}
	return n, nil
}

func clampInt(v, lo, hi int) int {
	return min(max(v, lo), hi)
}

func requestIDFrom(r *http.Request) string {
	if id, ok := r.Context().Value(requestIDKey).(string); ok {
		return id
	}
	return ""
}

func withRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}
