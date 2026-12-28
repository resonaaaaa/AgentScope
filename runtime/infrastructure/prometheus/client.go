package prometheus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/resonaaaaa/AgentScope/internal/telemetry"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

const (
	defaultRequestTimeout  = 3 * time.Second
	defaultCacheTTL        = 5 * time.Second
	defaultHealthStaleAge  = 45 * time.Second
	maxResponseBytes       = 4 << 20
	collectorScrapeJobName = "agentscope-otel-collector"
)

type queryRule struct {
	name string
	unit string
	expr func(window string, rateWindow string) string
}

// Safe terminal throughput uses regex match across completed/failed/cancelled so a missing
// failure or cancellation series never collapses the sum to empty, while total collector loss
// still produces no_data instead of a synthetic zero.
// Safe success rate uses completed / (completed + failed) where each side falls back to 0
// ONLY when the peer series exists; when neither completed nor failed has samples (or both are 0),
// the expression returns empty / NaN (no_data), never a fake 0% or 100%.
var groupRules = map[string][]queryRule{
	d.MetricsGroupTasks: {
		{
			name: "tasks.throughput",
			unit: "tasks/s",
			expr: func(_, rw string) string {
				// rate drops __name__. Keep the outcomes distinct until the final sum.
				return fmt.Sprintf(`sum(
label_replace(rate(agentscope_tasks_completed_total[%[1]s]), "outcome", "completed", "", "")
or label_replace(rate(agentscope_tasks_failed_total[%[1]s]), "outcome", "failed", "", "")
or label_replace(rate(agentscope_tasks_cancelled_total[%[1]s]), "outcome", "cancelled", "", "")
)`, rw)
			},
		},
		{
			name: "tasks.created_rate",
			unit: "tasks/s",
			expr: func(_, rw string) string {
				return fmt.Sprintf(`sum(rate(agentscope_tasks_created_total[%s]))`, rw)
			},
		},
		{
			name: "tasks.success_rate",
			unit: "ratio",
			expr: func(w, _ string) string {
				comp := fmt.Sprintf(`sum(increase(agentscope_tasks_completed_total[%s]))`, w)
				fail := fmt.Sprintf(`sum(increase(agentscope_tasks_failed_total[%s]))`, w)
				safeComp := fmt.Sprintf(`(%s or (0 * %s))`, comp, fail)
				safeFail := fmt.Sprintf(`(%s or (0 * %s))`, fail, comp)
				return fmt.Sprintf(`%s / (%s + %s)`, safeComp, safeComp, safeFail)
			},
		},
		{
			name: "tasks.pending",
			unit: "tasks",
			expr: func(_, _ string) string {
				return `max(agentscope_tasks_pending)`
			},
		},
	},
	d.MetricsGroupAttempts: {
		{
			name: "attempts.duration_p50",
			unit: "s",
			expr: func(_, rw string) string {
				return fmt.Sprintf(`histogram_quantile(0.50, sum by (le) (rate(agentscope_attempt_duration_seconds_bucket[%s])))`, rw)
			},
		},
		{
			name: "attempts.duration_p95",
			unit: "s",
			expr: func(_, rw string) string {
				return fmt.Sprintf(`histogram_quantile(0.95, sum by (le) (rate(agentscope_attempt_duration_seconds_bucket[%s])))`, rw)
			},
		},
		{
			name: "scheduler.lease_lost",
			unit: "events",
			expr: func(w, _ string) string {
				return fmt.Sprintf(`sum(increase(agentscope_scheduler_lease_lost_total[%s]))`, w)
			},
		},
	},
	d.MetricsGroupWorkers: {
		{
			name: "workers.active_processes",
			unit: "workers",
			expr: func(_, _ string) string {
				return `sum(agentscope_worker_active)`
			},
		},
		{
			name: "workers.executing",
			unit: "attempts",
			expr: func(_, _ string) string {
				return `sum(agentscope_worker_executing)`
			},
		},
	},
	d.MetricsGroupOutbox: {
		{
			name: "outbox.pending",
			unit: "events",
			expr: func(_, _ string) string {
				return `max(agentscope_outbox_pending)`
			},
		},
		{
			name: "outbox.oldest_pending_age",
			unit: "s",
			expr: func(_, _ string) string {
				return `max(agentscope_outbox_oldest_pending_age_seconds)`
			},
		},
		{
			name: "outbox.delivered",
			unit: "events",
			expr: func(w, _ string) string {
				return fmt.Sprintf(`sum(increase(agentscope_outbox_delivered_total[%s]))`, w)
			},
		},
		{
			name: "outbox.failed",
			unit: "events",
			expr: func(w, _ string) string {
				return fmt.Sprintf(`sum(increase(agentscope_outbox_failed_total[%s]))`, w)
			},
		},
		{
			name: "outbox.retries",
			unit: "events",
			expr: func(w, _ string) string {
				return fmt.Sprintf(`sum(increase(agentscope_outbox_retries_total[%s]))`, w)
			},
		},
		{
			name: "outbox.delivery_duration_p95",
			unit: "s",
			expr: func(_, rw string) string {
				return fmt.Sprintf(`histogram_quantile(0.95, sum by (le) (rate(agentscope_outbox_delivery_duration_seconds_bucket[%s])))`, rw)
			},
		},
		{
			name: "outbox.delivery_lag_p95",
			unit: "s",
			expr: func(_, rw string) string {
				return fmt.Sprintf(`histogram_quantile(0.95, sum by (le) (rate(agentscope_outbox_delivery_lag_seconds_bucket[%s])))`, rw)
			},
		},
	},
	d.MetricsGroupSSE: {
		{
			name: "sse.active",
			unit: "connections",
			expr: func(_, _ string) string {
				return `sum(agentscope_sse_active)`
			},
		},
		{
			name: "sse.events",
			unit: "events",
			expr: func(w, _ string) string {
				return fmt.Sprintf(`sum(increase(agentscope_sse_events_total[%s]))`, w)
			},
		},
		{
			name: "sse.backfilled",
			unit: "events",
			expr: func(w, _ string) string {
				return fmt.Sprintf(`sum(increase(agentscope_sse_backfilled_total[%s]))`, w)
			},
		},
		{
			name: "sse.reconnects",
			unit: "events",
			expr: func(w, _ string) string {
				return fmt.Sprintf(`sum(increase(agentscope_sse_reconnects_total[%s]))`, w)
			},
		},
		{
			name: "sse.slow_consumers",
			unit: "events",
			expr: func(w, _ string) string {
				return fmt.Sprintf(`sum(increase(agentscope_sse_slow_consumers_total[%s]))`, w)
			},
		},
		{
			name: "sse.duration_p95",
			unit: "s",
			expr: func(_, rw string) string {
				return fmt.Sprintf(`histogram_quantile(0.95, sum by (le) (rate(agentscope_sse_duration_seconds_bucket[%s])))`, rw)
			},
		},
	},
}

// RateWindowForStep ensures the rate window covers at least 4 scrape intervals (5s scrape -> >= 1m).
func RateWindowForStep(stepSeconds int64) string {
	secs := max(stepSeconds*2, 60)
	return fmt.Sprintf("%ds", secs)
}

// StaleThresholdForStep defines when the latest valid sample in a range query is considered stale.
func StaleThresholdForStep(stepSeconds int64) time.Duration {
	return max(time.Duration(stepSeconds*3)*time.Second, 60*time.Second)
}

type cachedEntry struct {
	res       d.MetricsResponse
	expiresAt time.Time
}

type inflightCall struct {
	done chan struct{}
	res  d.MetricsResponse
	err  error
}

type Client struct {
	baseURL       string
	deploymentEnv string
	httpClient    *http.Client
	cacheTTL      time.Duration
	nowFn         func() time.Time

	mu       sync.Mutex
	cache    map[string]cachedEntry
	inflight map[string]*inflightCall
}

func NewClient(rawURL, deploymentEnv string, httpClient *http.Client) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid prometheus URL")
	}
	base := strings.TrimRight(u.String(), "/")
	hc := &http.Client{
		Timeout: defaultRequestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if httpClient != nil {
		cp := *httpClient
		cp.CheckRedirect = hc.CheckRedirect
		if cp.Timeout <= 0 {
			cp.Timeout = defaultRequestTimeout
		}
		hc = &cp
	}
	return &Client{
		baseURL:       base,
		deploymentEnv: deploymentEnv,
		httpClient:    hc,
		cacheTTL:      defaultCacheTTL,
		nowFn:         func() time.Time { return time.Now().UTC() },
		cache:         make(map[string]cachedEntry),
		inflight:      make(map[string]*inflightCall),
	}, nil
}

// CheckMetricsHealth checks Prometheus readiness, collector scrape liveness, and sample freshness.
func (c *Client) CheckMetricsHealth(ctx context.Context) d.ComponentHealth {
	checked := c.nowFn().UTC().Truncate(time.Microsecond)
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, c.baseURL+"/-/ready", nil)
	if err != nil {
		return d.ComponentHealth{Status: "degraded", CheckedAt: checked, ReasonCode: "metrics_unreachable"}
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return d.ComponentHealth{Status: "degraded", CheckedAt: checked, ReasonCode: "metrics_unreachable"}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	if resp.StatusCode != http.StatusOK {
		return d.ComponentHealth{Status: "degraded", CheckedAt: checked, ReasonCode: "metrics_unready"}
	}

	degraded := func(reason string) d.ComponentHealth {
		return d.ComponentHealth{Status: "degraded", CheckedAt: checked, ReasonCode: reason}
	}
	upVal, hasUp, err := c.queryInstantScalar(rctx, fmt.Sprintf(`max(up{job="%s"})`, collectorScrapeJobName))
	if err != nil {
		return degraded("metrics_query_failed")
	}
	if !hasUp {
		return degraded("collector_no_samples")
	}
	if upVal != 1 {
		return degraded("collector_unreachable")
	}

	expr := fmt.Sprintf(`max(agentscope_backlog_sampled_unix_seconds{job=%q,deployment_environment_name=%q,service_instance_id=%q})`,
		collectorScrapeJobName, c.deploymentEnv, telemetry.InstanceID())
	lastTS, hasTS, err := c.queryInstantScalar(rctx, expr)
	if err != nil {
		return degraded("metrics_query_failed")
	}
	if !hasTS {
		return degraded("metrics_no_samples")
	}
	if math.Abs(float64(checked.Unix())-lastTS) > defaultHealthStaleAge.Seconds() {
		return degraded("metrics_stale")
	}

	return d.ComponentHealth{Status: "healthy", CheckedAt: checked}
}

type promInstantResponse struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Value []any `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

func (c *Client) queryInstantScalar(ctx context.Context, expr string) (float64, bool, error) {
	q := url.Values{}
	q.Set("query", expr)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1/query?"+q.Encode(), nil)
	if err != nil {
		return 0, false, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return 0, false, errors.New("instant query failed")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || int64(len(raw)) > maxResponseBytes {
		return 0, false, errors.New("instant query too large")
	}
	var parsed promInstantResponse
	if json.Unmarshal(raw, &parsed) != nil || parsed.Status != "success" || parsed.Data.ResultType != "vector" {
		return 0, false, errors.New("invalid instant response")
	}
	if len(parsed.Data.Result) == 0 {
		return 0, false, nil
	}
	if len(parsed.Data.Result) != 1 || len(parsed.Data.Result[0].Value) != 2 {
		return 0, false, errors.New("invalid instant vector")
	}
	valStr, ok := parsed.Data.Result[0].Value[1].(string)
	if !ok {
		return 0, false, nil
	}
	v, err := strconv.ParseFloat(valStr, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false, nil
	}
	return v, true, nil
}

func (c *Client) QueryMetrics(ctx context.Context, group string, spec d.MetricsWindowSpec, end time.Time) (d.MetricsResponse, error) {
	rules, ok := groupRules[group]
	if !ok {
		return d.MetricsResponse{}, d.ErrInvalidRequest
	}
	end = end.UTC().Truncate(time.Second)
	cacheKey := group + ":" + spec.Window

	c.mu.Lock()
	if entry, ok := c.cache[cacheKey]; ok && c.nowFn().Before(entry.expiresAt) {
		c.mu.Unlock()
		return entry.res, nil
	}
	if call, ok := c.inflight[cacheKey]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.res, call.err
		case <-ctx.Done():
			return d.MetricsResponse{}, d.ErrMetricsUnavailable
		}
	}
	call := &inflightCall{done: make(chan struct{})}
	c.inflight[cacheKey] = call
	c.mu.Unlock()

	res, err := c.fetchGroup(ctx, group, rules, spec, end)

	c.mu.Lock()
	call.res = res
	call.err = err
	close(call.done)
	delete(c.inflight, cacheKey)
	if err == nil {
		c.cache[cacheKey] = cachedEntry{res: res, expiresAt: c.nowFn().Add(c.cacheTTL)}
	}
	c.mu.Unlock()
	return res, err
}

func (c *Client) fetchGroup(ctx context.Context, group string, rules []queryRule, spec d.MetricsWindowSpec, end time.Time) (d.MetricsResponse, error) {
	start := end.Add(-spec.Duration)
	rateWin := RateWindowForStep(spec.StepSeconds)
	out := d.MetricsResponse{
		Group:         group,
		Window:        spec.Window,
		DeploymentEnv: c.deploymentEnv,
		Start:         start,
		End:           end,
		StepSeconds:   spec.StepSeconds,
		Series:        make([]d.MetricSeries, len(rules)),
	}

	var (
		wg          sync.WaitGroup
		mu          sync.Mutex
		failedCount int
	)
	for i, rule := range rules {
		wg.Go(func() {
			expr := rule.expr(spec.Window, rateWin)
			series, failed := c.queryRange(ctx, rule.name, rule.unit, expr, start, end, spec.StepSeconds)
			mu.Lock()
			out.Series[i] = series
			if failed {
				failedCount++
			}
			mu.Unlock()
		})
	}
	wg.Wait()
	if failedCount == len(rules) {
		return d.MetricsResponse{}, d.ErrMetricsUnavailable
	}
	return out, nil
}

type promRangeResponse struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Values [][]any `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

func (c *Client) queryRange(
	ctx context.Context,
	name, unit, expr string,
	start, end time.Time,
	stepSeconds int64,
) (d.MetricSeries, bool) {
	rctx, cancel := context.WithTimeout(ctx, defaultRequestTimeout)
	defer cancel()

	q := url.Values{}
	q.Set("query", expr)
	q.Set("start", strconv.FormatInt(start.Unix(), 10))
	q.Set("end", strconv.FormatInt(end.Unix(), 10))
	q.Set("step", strconv.FormatInt(stepSeconds, 10))

	req, err := http.NewRequestWithContext(rctx, http.MethodGet, c.baseURL+"/api/v1/query_range?"+q.Encode(), nil)
	if err != nil {
		return d.MetricSeries{Name: name, Unit: unit, Status: "error", ReasonCode: "query_failed", Points: []d.MetricPoint{}}, true
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return d.MetricSeries{Name: name, Unit: unit, Status: "error", ReasonCode: "upstream_unreachable", Points: []d.MetricPoint{}}, true
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return d.MetricSeries{Name: name, Unit: unit, Status: "error", ReasonCode: "upstream_error", Points: []d.MetricPoint{}}, true
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || int64(len(raw)) > maxResponseBytes {
		return d.MetricSeries{Name: name, Unit: unit, Status: "error", ReasonCode: "response_invalid", Points: []d.MetricPoint{}}, true
	}
	var parsed promRangeResponse
	if json.Unmarshal(raw, &parsed) != nil || parsed.Status != "success" {
		return d.MetricSeries{Name: name, Unit: unit, Status: "error", ReasonCode: "response_invalid", Points: []d.MetricPoint{}}, true
	}

	// Build uniform step grid with explicit null gaps for missing/NaN samples.
	valueByTS := make(map[int64]*float64)
	var lastSampled *time.Time
	if len(parsed.Data.Result) > 0 {
		for _, pair := range parsed.Data.Result[0].Values {
			if len(pair) != 2 {
				continue
			}
			tsFloat, ok1 := pair[0].(float64)
			valStr, ok2 := pair[1].(string)
			if !ok1 || !ok2 {
				continue
			}
			ts := int64(math.Round(tsFloat))
			fv, err := strconv.ParseFloat(valStr, 64)
			if err != nil || math.IsNaN(fv) || math.IsInf(fv, 0) {
				valueByTS[ts] = nil
				continue
			}
			v := fv
			valueByTS[ts] = &v
			t := time.Unix(ts, 0).UTC()
			if lastSampled == nil || t.After(*lastSampled) {
				lastSampled = &t
			}
		}
	}

	points := make([]d.MetricPoint, 0)
	hasAnyValue := false
	for ts := start.Unix(); ts <= end.Unix(); ts += stepSeconds {
		val := valueByTS[ts]
		if val != nil {
			hasAnyValue = true
		}
		points = append(points, d.MetricPoint{
			Timestamp: time.Unix(ts, 0).UTC(),
			Value:     val,
		})
	}
	status := "ok"
	reason := ""
	if !hasAnyValue {
		status = "no_data"
		reason = "no_samples"
	} else if lastSampled != nil && end.Sub(*lastSampled) > StaleThresholdForStep(stepSeconds) {
		status = "stale"
		reason = "samples_stale"
	}
	return d.MetricSeries{
		Name:       name,
		Unit:       unit,
		Status:     status,
		ReasonCode: reason,
		SampledAt:  lastSampled,
		Points:     points,
	}, false
}
