package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/arnavsharma990/consistent-hash-ring/pkg/cluster"
	"github.com/arnavsharma990/consistent-hash-ring/pkg/metrics"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	reg := metrics.NewRegistry()
	cl := cluster.New(cluster.Config{
		Replicas: 40, ReplicationFactor: 2, NodeCapacity: 8, Registry: reg,
	})
	for i, id := range []string{"a", "b", "c"} {
		if err := cl.AddNode(id, fmt.Sprintf("zone-%d", i), 1); err != nil {
			t.Fatalf("AddNode: %v", err)
		}
	}
	return New(Config{
		Cluster:  cl,
		Registry: reg,
		Version:  "test",
		Commit:   "deadbeef",
		Started:  time.Now().Add(-time.Minute),
	})
}

func do(t *testing.T, srv *Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func decodeInto(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
}

type nodeJSON struct {
	ID     string `json:"id"`
	Zone   string `json:"zone"`
	Weight int    `json:"weight"`
	Status string `json:"status"`
	Vnodes int    `json:"vnodes"`
}

func TestHealthAndInfo(t *testing.T) {
	srv := newTestServer(t)

	rec := do(t, srv, http.MethodGet, "/api/v1/health", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d", rec.Code)
	}
	var health map[string]any
	decodeInto(t, rec, &health)
	if health["status"] != "ok" || health["version"] != "test" || health["commit"] != "deadbeef" {
		t.Fatalf("health = %v", health)
	}
	if id := rec.Header().Get("X-Request-Id"); id == "" {
		t.Fatal("missing X-Request-Id header")
	}

	rec = do(t, srv, http.MethodGet, "/api/v1/info", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("info status = %d", rec.Code)
	}
	var info map[string]any
	decodeInto(t, rec, &info)
	if info["replicationFactor"].(float64) != 2 {
		t.Fatalf("info = %v", info)
	}
}

func TestRingEndpoints(t *testing.T) {
	srv := newTestServer(t)

	rec := do(t, srv, http.MethodGet, "/api/v1/ring", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("ring status = %d", rec.Code)
	}
	var ringBody struct {
		Config map[string]any `json:"config"`
		Nodes  []nodeJSON     `json:"nodes"`
	}
	decodeInto(t, rec, &ringBody)
	if len(ringBody.Nodes) != 3 || ringBody.Config["replicas"].(float64) != 40 {
		t.Fatalf("ring = %+v", ringBody)
	}

	rec = do(t, srv, http.MethodPost, "/api/v1/ring/nodes", map[string]any{"id": "d", "zone": "zone-9", "weight": 2})
	if rec.Code != http.StatusCreated {
		t.Fatalf("add status = %d: %s", rec.Code, rec.Body.String())
	}
	var node nodeJSON
	decodeInto(t, rec, &node)
	if node.ID != "d" || node.Weight != 2 || node.Status != "up" {
		t.Fatalf("added node = %+v", node)
	}

	rec = do(t, srv, http.MethodPost, "/api/v1/ring/nodes", map[string]any{"id": "d"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate add status = %d", rec.Code)
	}
	rec = do(t, srv, http.MethodPost, "/api/v1/ring/nodes", map[string]any{"id": ""})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty id status = %d", rec.Code)
	}

	rec = do(t, srv, http.MethodPatch, "/api/v1/ring/nodes/d", map[string]any{"weight": 4})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch weight status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = do(t, srv, http.MethodPatch, "/api/v1/ring/nodes/d", map[string]any{"status": "down"})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d", rec.Code)
	}
	decodeInto(t, rec, &node)
	if node.Status != "down" || node.Weight != 4 {
		t.Fatalf("patched node = %+v", node)
	}
	rec = do(t, srv, http.MethodPatch, "/api/v1/ring/nodes/d", map[string]any{"status": "exploded"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad status = %d", rec.Code)
	}
	rec = do(t, srv, http.MethodPatch, "/api/v1/ring/nodes/d", map[string]any{})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty patch = %d", rec.Code)
	}

	rec = do(t, srv, http.MethodDelete, "/api/v1/ring/nodes/d", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d", rec.Code)
	}
	rec = do(t, srv, http.MethodDelete, "/api/v1/ring/nodes/d", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second delete status = %d", rec.Code)
	}

	rec = do(t, srv, http.MethodGet, "/api/v1/ring/points", nil)
	var points struct {
		Points []struct {
			Node     string  `json:"node"`
			Fraction float64 `json:"fraction"`
			Index    int     `json:"index"`
		} `json:"points"`
		Vnodes int `json:"vnodes"`
	}
	decodeInto(t, rec, &points)
	if rec.Code != http.StatusOK || points.Vnodes != 120 || len(points.Points) != 120 {
		t.Fatalf("points = %d, want 120 (status %d)", len(points.Points), rec.Code)
	}
	for i, p := range points.Points {
		if p.Fraction < 0 || p.Fraction >= 1 || p.Index != i {
			t.Fatalf("point %d = %+v", i, p)
		}
		if i > 0 && points.Points[i-1].Fraction > p.Fraction {
			t.Fatalf("points not sorted at %d", i)
		}
	}
}

func TestRouteEndpoint(t *testing.T) {
	srv := newTestServer(t)

	rec := do(t, srv, http.MethodGet, "/api/v1/route?key=user:42&n=2", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("route status = %d", rec.Code)
	}
	var route struct {
		Primary     string  `json:"primary"`
		KeyFraction float64 `json:"keyFraction"`
		Replicas    []struct {
			Node    string `json:"node"`
			Primary bool   `json:"primary"`
		} `json:"replicas"`
	}
	decodeInto(t, rec, &route)
	if route.Primary == "" || len(route.Replicas) != 2 || !route.Replicas[0].Primary {
		t.Fatalf("route = %+v", route)
	}
	if route.KeyFraction < 0 || route.KeyFraction >= 1 {
		t.Fatalf("keyFraction = %v", route.KeyFraction)
	}

	rec = do(t, srv, http.MethodGet, "/api/v1/route", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing key status = %d", rec.Code)
	}
	rec = do(t, srv, http.MethodGet, "/api/v1/route?key=k&n=abc", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad n status = %d", rec.Code)
	}
}

func TestDistributionEndpoint(t *testing.T) {
	srv := newTestServer(t)

	rec := do(t, srv, http.MethodGet, "/api/v1/distribution?samples=2000", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var dist struct {
		Samples      int64   `json:"samples"`
		BalanceScore float64 `json:"balanceScore"`
		Nodes        []struct {
			Node  string  `json:"node"`
			Share float64 `json:"share"`
		} `json:"nodes"`
	}
	decodeInto(t, rec, &dist)
	if dist.Samples != 2000 || len(dist.Nodes) != 3 || dist.BalanceScore <= 0 {
		t.Fatalf("distribution = %+v", dist)
	}
}

func TestSimulateEndpoint(t *testing.T) {
	srv := newTestServer(t)

	rec := do(t, srv, http.MethodGet, "/api/v1/simulate?mode=add&node=d&weight=1&keys=5000", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("add status = %d: %s", rec.Code, rec.Body.String())
	}
	var sim struct {
		Mode  string `json:"mode"`
		Keys  int    `json:"keys"`
		Churn struct {
			Movement    float64 `json:"movement"`
			Theoretical float64 `json:"theoretical"`
			Moved       int     `json:"moved"`
			PerNode     map[string]struct {
				Lost   int `json:"lost"`
				Gained int `json:"gained"`
			} `json:"perNode"`
		} `json:"churn"`
		Before struct {
			Nodes  []string `json:"nodes"`
			Points []struct {
				Node     string  `json:"node"`
				Fraction float64 `json:"fraction"`
			} `json:"points"`
			Distribution struct {
				BalanceScore float64 `json:"balanceScore"`
			} `json:"distribution"`
		} `json:"before"`
		After struct {
			Nodes []string `json:"nodes"`
		} `json:"after"`
	}
	decodeInto(t, rec, &sim)
	if sim.Mode != "add" || sim.Keys != 5000 {
		t.Fatalf("sim = %+v", sim)
	}
	if len(sim.Before.Nodes) != 3 || len(sim.After.Nodes) != 4 {
		t.Fatalf("nodes before=%v after=%v", sim.Before.Nodes, sim.After.Nodes)
	}
	if len(sim.Before.Points) == 0 || sim.Before.Distribution.BalanceScore <= 0 {
		t.Fatalf("before view = %+v", sim.Before)
	}
	// Adding a fourth equal node should move roughly a quarter of keys.
	if sim.Churn.Movement < 0.1 || sim.Churn.Movement > 0.45 {
		t.Fatalf("movement = %v", sim.Churn.Movement)
	}
	if sim.Churn.Moved != 0 && sim.Churn.PerNode["d"].Gained == 0 {
		t.Fatalf("new node gained nothing: %+v", sim.Churn.PerNode)
	}
	if sim.Churn.Theoretical <= 0 {
		t.Fatalf("theoretical = %v", sim.Churn.Theoretical)
	}

	if rec := do(t, srv, http.MethodGet, "/api/v1/simulate?mode=remove&node=a&keys=5000", nil); rec.Code != http.StatusOK {
		t.Fatalf("remove status = %d", rec.Code)
	}
	if rec := do(t, srv, http.MethodGet, "/api/v1/simulate?mode=add&node=a", nil); rec.Code != http.StatusConflict {
		t.Fatalf("existing add status = %d", rec.Code)
	}
	if rec := do(t, srv, http.MethodGet, "/api/v1/simulate?mode=remove&node=zzz", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing remove status = %d", rec.Code)
	}
	if rec := do(t, srv, http.MethodGet, "/api/v1/simulate?mode=explode&node=a", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad mode status = %d", rec.Code)
	}
	if rec := do(t, srv, http.MethodGet, "/api/v1/simulate", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing node status = %d", rec.Code)
	}
}

func TestCacheEndpoints(t *testing.T) {
	srv := newTestServer(t)

	rec := do(t, srv, http.MethodPut, "/api/v1/cache/user:1", map[string]string{"value": "alice"})
	if rec.Code != http.StatusOK {
		t.Fatalf("put status = %d: %s", rec.Code, rec.Body.String())
	}
	var put struct {
		Stored bool `json:"stored"`
		Route  struct {
			Primary string `json:"primary"`
		} `json:"route"`
	}
	decodeInto(t, rec, &put)
	if !put.Stored || put.Route.Primary == "" {
		t.Fatalf("put = %+v", put)
	}

	rec = do(t, srv, http.MethodGet, "/api/v1/cache/user:1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d", rec.Code)
	}
	var got struct {
		Found    bool   `json:"found"`
		Value    string `json:"value"`
		ServedBy string `json:"servedBy"`
	}
	decodeInto(t, rec, &got)
	if !got.Found || got.Value != "alice" || got.ServedBy == "" {
		t.Fatalf("get = %+v", got)
	}

	rec = do(t, srv, http.MethodGet, "/api/v1/cache/absent", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing get status = %d", rec.Code)
	}
	var miss struct {
		Found bool `json:"found"`
	}
	decodeInto(t, rec, &miss)
	if miss.Found {
		t.Fatal("missing key reported found")
	}

	rec = do(t, srv, http.MethodDelete, "/api/v1/cache/user:1", nil)
	var del struct {
		Deleted bool `json:"deleted"`
	}
	decodeInto(t, rec, &del)
	if rec.Code != http.StatusOK || !del.Deleted {
		t.Fatalf("delete = %+v (status %d)", del, rec.Code)
	}
	if rec := do(t, srv, http.MethodGet, "/api/v1/cache/user:1", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete status = %d", rec.Code)
	}

	rec = do(t, srv, http.MethodPut, "/api/v1/cache/bad", "not an object")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad body status = %d", rec.Code)
	}
}

func TestExportImport(t *testing.T) {
	srv := newTestServer(t)
	rec := do(t, srv, http.MethodGet, "/api/v1/export", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Disposition") == "" {
		t.Fatalf("export status = %d", rec.Code)
	}
	snapshot := rec.Body.Bytes()

	fresh := New(Config{Cluster: cluster.New(cluster.Config{Replicas: 40, NodeCapacity: 8}), Version: "test"})
	rec = do(t, fresh, http.MethodPost, "/api/v1/import", json.RawMessage(snapshot))
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = do(t, fresh, http.MethodGet, "/api/v1/ring", nil)
	var ringBody struct {
		Nodes []nodeJSON `json:"nodes"`
	}
	decodeInto(t, rec, &ringBody)
	if len(ringBody.Nodes) != 3 {
		t.Fatalf("imported nodes = %d", len(ringBody.Nodes))
	}

	rec = do(t, fresh, http.MethodPost, "/api/v1/import", map[string]any{"ring": map[string]any{"hasher": "nope"}, "nodes": []any{}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad import status = %d", rec.Code)
	}
}

func TestStatsAndMetrics(t *testing.T) {
	srv := newTestServer(t)

	rec := do(t, srv, http.MethodGet, "/api/v1/stats", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("stats status = %d", rec.Code)
	}
	var stats struct {
		Nodes        int `json:"nodes"`
		Distribution struct {
			BalanceScore float64 `json:"balanceScore"`
		} `json:"distribution"`
	}
	decodeInto(t, rec, &stats)
	if stats.Nodes != 3 || stats.Distribution.BalanceScore <= 0 {
		t.Fatalf("stats = %+v", stats)
	}

	rec = do(t, srv, http.MethodGet, "/metrics", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "ringmesh_routes_total") ||
		!strings.Contains(body, "ringmesh_route_duration_seconds_bucket") {
		t.Fatalf("metrics body:\n%s", body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("metrics content-type = %q", ct)
	}
}

func TestMetricsWithoutRegistry(t *testing.T) {
	srv := New(Config{Cluster: cluster.New(cluster.Config{})})
	rec := do(t, srv, http.MethodGet, "/metrics", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "no metrics registry") {
		t.Fatalf("metrics = %d %q", rec.Code, rec.Body.String())
	}
}

func TestBenchEndpoint(t *testing.T) {
	srv := newTestServer(t)
	rec := do(t, srv, http.MethodGet, "/api/v1/bench?iters=1000", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("bench status = %d", rec.Code)
	}
	var bench struct {
		Iters     int     `json:"iters"`
		NsPerOp   float64 `json:"nsPerOp"`
		OpsPerSec float64 `json:"opsPerSec"`
	}
	decodeInto(t, rec, &bench)
	if bench.Iters != 1000 || bench.NsPerOp <= 0 || bench.OpsPerSec <= 0 {
		t.Fatalf("bench = %+v", bench)
	}

	rec = do(t, srv, http.MethodGet, "/api/v1/bench?iters=abc", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad iters status = %d", rec.Code)
	}
}

func TestDashboardServed(t *testing.T) {
	srv := newTestServer(t)

	rec := do(t, srv, http.MethodGet, "/", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "RingScope") || !strings.Contains(body, "app.js") {
		t.Fatalf("dashboard body starts: %.120s", body)
	}

	for _, asset := range []string{"/styles.css", "/app.js", "/favicon.svg"} {
		rec = do(t, srv, http.MethodGet, asset, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", asset, rec.Code)
		}
	}
}

func TestUnknownAPIRoute(t *testing.T) {
	srv := newTestServer(t)
	rec := do(t, srv, http.MethodGet, "/api/v1/nope", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	var body map[string]any
	decodeInto(t, rec, &body)
	errObj, _ := body["error"].(map[string]any)
	if errObj == nil || errObj["code"] != "not_found" {
		t.Fatalf("body = %v", body)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	srv := newTestServer(t)
	rec := do(t, srv, http.MethodPost, "/api/v1/health", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestCORSPreflight(t *testing.T) {
	srv := newTestServer(t)
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/ring", nil)
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set("Access-Control-Request-Method", "GET")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("allow-origin = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); !strings.Contains(got, "PATCH") {
		t.Fatalf("allow-methods = %q", got)
	}
}

func TestRequestIDPassthrough(t *testing.T) {
	srv := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.Header.Set("X-Request-Id", "abc123")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-Request-Id"); got != "abc123" {
		t.Fatalf("request id = %q", got)
	}
}

func TestRecoverer(t *testing.T) {
	srv := New(Config{Cluster: cluster.New(cluster.Config{})})
	panicky := srv.recoverer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))
	rec := httptest.NewRecorder()
	panicky.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "internal") {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestLogging(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	srv := New(Config{Cluster: cluster.New(cluster.Config{}), Logger: logger})
	do(t, srv, http.MethodGet, "/api/v1/health", nil)
	if !strings.Contains(buf.String(), `"path":"/api/v1/health"`) {
		t.Fatalf("log = %s", buf.String())
	}
	if !strings.Contains(buf.String(), `"status":200`) {
		t.Fatalf("log = %s", buf.String())
	}
}
