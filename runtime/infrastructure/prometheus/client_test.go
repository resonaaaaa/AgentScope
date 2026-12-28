package prometheus

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func TestNewClientValidation(t *testing.T) {
	for _, bad := range []string{"", "ftp://prom:9090", "http://user:pass@prom:9090", "http://prom:9090?a=1"} {
		if _, err := NewClient(bad, "dev", nil); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestPromQLRulesMatchSafeMissingSeriesSemantics(t *testing.T) {
	// Verify the built-in expressions use missing-series-safe forms (no fragile sum+sum+sum).
	taskRules := groupRules[d.MetricsGroupTasks]
	throughputExpr := taskRules[0].expr("15m", "60s")
	for _, kind := range []string{"completed", "failed", "cancelled"} {
		part := fmt.Sprintf(`label_replace(rate(agentscope_tasks_%s_total[60s]), "outcome", "%s", "", "")`, kind, kind)
		if !strings.Contains(throughputExpr, part) {
			t.Fatalf("missing distinct outcome %s: %s", kind, throughputExpr)
		}
	}
	if strings.Count(throughputExpr, "or label_replace") != 2 {
		t.Fatalf("missing-series-safe union required: %s", throughputExpr)
	}
	successExpr := taskRules[2].expr("15m", "60s")
	if !strings.Contains(successExpr, "or (0 *") {
		t.Fatalf("success rate expression must guard missing peer series without fabricating 0 when both absent: %s", successExpr)
	}
}

func TestSuccessRateScenariosAndStaleDetection(t *testing.T) {
	type scenario struct {
		name           string
		completed      *float64
		failed         *float64
		cancelled      *float64
		wantStatus     string
		wantSuccessVal *float64
	}
	f := func(v float64) *float64 { return &v }
	scenarios := []scenario{
		{"all_succeeded_missing_failed", f(100), nil, nil, "ok", f(1.0)},
		{"all_failed_missing_completed", nil, f(20), nil, "ok", f(0.0)},
		{"cancelled_only_no_valid_denominator", nil, nil, f(15), "no_data", nil},
		{"mixed_succeeded_and_failed", f(75), f(25), nil, "ok", f(0.75)},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			end := time.Unix(1700000900, 0).UTC()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query().Get("query")
				w.Header().Set("Content-Type", "application/json")

				// Evaluate the exact success_rate formula against scenario counters.
				if strings.Contains(q, "increase(agentscope_tasks_completed_total") && strings.Contains(q, "agentscope_tasks_failed_total") {
					var result []any
					if sc.completed != nil || sc.failed != nil {
						cVal := 0.0
						if sc.completed != nil {
							cVal = *sc.completed
						}
						fVal := 0.0
						if sc.failed != nil {
							fVal = *sc.failed
						}
						if cVal+fVal > 0 {
							ratio := cVal / (cVal + fVal)
							result = []any{map[string]any{
								"values": []any{[]any{float64(end.Unix()), fmt.Sprintf("%.4f", ratio)}},
							}}
						}
					}
					_ = json.NewEncoder(w).Encode(map[string]any{
						"status": "success",
						"data":   map[string]any{"resultType": "matrix", "result": result},
					})
					return
				}
				if strings.Count(q, "label_replace(rate(agentscope_tasks_") == 3 {
					total := 0.0
					hasAny := false
					for _, ptr := range []*float64{sc.completed, sc.failed, sc.cancelled} {
						if ptr != nil {
							total += *ptr
							hasAny = true
						}
					}
					var result []any
					if hasAny {
						result = []any{map[string]any{
							"values": []any{[]any{float64(end.Unix()), fmt.Sprintf("%.4f", total/60.0)}},
						}}
					}
					_ = json.NewEncoder(w).Encode(map[string]any{
						"status": "success",
						"data":   map[string]any{"resultType": "matrix", "result": result},
					})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "success",
					"data":   map[string]any{"resultType": "matrix", "result": []any{}},
				})
			}))
			defer srv.Close()

			c, err := NewClient(srv.URL, "test", srv.Client())
			if err != nil {
				t.Fatal(err)
			}
			spec, _ := d.ParseMetricsWindow("15m")
			res, err := c.QueryMetrics(t.Context(), d.MetricsGroupTasks, spec, end)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			throughput := res.Series[0]
			if throughput.Status != "ok" {
				t.Fatalf("expected throughput ok for %s, got %+v", sc.name, throughput)
			}
			success := res.Series[2]
			if success.Status != sc.wantStatus {
				t.Fatalf("success rate status=%s want %s (%+v)", success.Status, sc.wantStatus, success)
			}
			if sc.wantSuccessVal != nil {
				last := success.Points[len(success.Points)-1]
				if last.Value == nil || *last.Value != *sc.wantSuccessVal {
					t.Fatalf("success rate val=%v want %v", last.Value, *sc.wantSuccessVal)
				}
			}
		})
	}
}

func TestCheckMetricsHealthDetectsCollectorDownAndStaleSamples(t *testing.T) {
	now := time.Unix(1700001000, 0).UTC()
	var mode atomic.Int32 // 0=healthy, 1=collector down, 2=samples stale

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/-/ready" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.URL.Path == "/api/v1/query" {
			q := r.URL.Query().Get("query")
			w.Header().Set("Content-Type", "application/json")
			m := mode.Load()
			collector := strings.Contains(q, "up{job=")
			if (collector && m == 3) || (!collector && m == 4) {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if (collector && m == 5) || (!collector && m == 6) {
				fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
				return
			}
			if strings.Contains(q, `up{job=`) {
				val := "1"
				if m == 1 {
					val = "0"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "success",
					"data":   map[string]any{"resultType": "vector", "result": []any{map[string]any{"value": []any{float64(now.Unix()), val}}}},
				})
				return
			}
			if strings.Contains(q, "agentscope_backlog_sampled_unix_seconds{") &&
				strings.Contains(q, `deployment_environment_name="test"`) && strings.Contains(q, "service_instance_id=") {
				ts := now.Add(-5 * time.Second).Unix()
				if m == 2 {
					ts = now.Add(-120 * time.Second).Unix()
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "success",
					"data":   map[string]any{"resultType": "vector", "result": []any{map[string]any{"value": []any{float64(now.Unix()), fmt.Sprintf("%d", ts)}}}},
				})
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, "test", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	c.nowFn = func() time.Time { return now }

	if h := c.CheckMetricsHealth(t.Context()); h.Status != "healthy" {
		t.Fatalf("expected healthy, got %+v", h)
	}
	mode.Store(1)
	if h := c.CheckMetricsHealth(t.Context()); h.Status != "degraded" || h.ReasonCode != "collector_unreachable" {
		t.Fatalf("expected degraded collector_unreachable, got %+v", h)
	}
	mode.Store(2)
	if h := c.CheckMetricsHealth(t.Context()); h.Status != "degraded" || h.ReasonCode != "metrics_stale" {
		t.Fatalf("expected degraded metrics_stale, got %+v", h)
	}
	for i, reason := range []string{"metrics_query_failed", "metrics_query_failed", "collector_no_samples", "metrics_no_samples"} {
		mode.Store(int32(i + 3))
		if h := c.CheckMetricsHealth(t.Context()); h.Status != "degraded" || h.ReasonCode != reason {
			t.Fatalf("case %d: expected %s, got %+v", i+3, reason, h)
		}
	}
	mode.Store(0)
	if h := c.CheckMetricsHealth(t.Context()); h.Status != "healthy" {
		t.Fatalf("expected recovery, got %+v", h)
	}
}

func TestQueryMetricsRangeMarksStaleGapsCacheAndTotalDisconnect(t *testing.T) {
	var hits atomic.Int32
	end := time.Unix(1700000900, 0).UTC()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query_range" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		hits.Add(1)
		q := r.URL.Query().Get("query")
		start := r.URL.Query().Get("start")
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(q, "agentscope_tasks_pending") {
			// Only historical sample at start (15m old -> stale) and a NaN gap.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success",
				"data": map[string]any{
					"resultType": "matrix",
					"result": []any{
						map[string]any{
							"values": []any{
								[]any{mustParseInt(start), "3"},
								[]any{mustParseInt(start) + 15, "NaN"},
							},
						},
					},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data":   map[string]any{"resultType": "matrix", "result": []any{}},
		})
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, "staging", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := d.ParseMetricsWindow("15m")
	res, err := c.QueryMetrics(t.Context(), d.MetricsGroupTasks, spec, end)
	if err != nil {
		t.Fatalf("QueryMetrics failed: %v", err)
	}
	pending := res.Series[3]
	if pending.Status != "stale" || pending.ReasonCode != "samples_stale" {
		t.Fatalf("expected stale status for 15m-old last sample, got %+v", pending)
	}
	if pending.Points[0].Value == nil || *pending.Points[0].Value != 3 || pending.Points[1].Value != nil {
		t.Fatalf("expected point[0]=3 and point[1]=nil gap")
	}

	firstHits := hits.Load()
	if _, err := c.QueryMetrics(t.Context(), d.MetricsGroupTasks, spec, end); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != firstHits {
		t.Fatalf("expected cached response without extra upstream calls")
	}

	// All sources disconnected -> ErrMetricsUnavailable
	srv.Close()
	if _, err := c.QueryMetrics(t.Context(), d.MetricsGroupSSE, spec, end); !errors.Is(err, d.ErrMetricsUnavailable) {
		t.Fatalf("expected ErrMetricsUnavailable when upstream closed, got %v", err)
	}
}

func mustParseInt(s string) float64 {
	var n int64
	for _, ch := range s {
		n = n*10 + int64(ch-'0')
	}
	return float64(n)
}
