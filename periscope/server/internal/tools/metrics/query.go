// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package metrics

// On-demand queries against a user's VictoriaMetrics store, served by the
// platform API for the Diagnostics tab's namespace-metrics cards. The
// shipper owns the data plane (it remote-writes samples); this file only
// reads: every query runs through the shipper's per-user dialer, so the
// platform never needs to resolve or reach the store by itself — and the
// queried series are the shipper's own, never wider than the user's scope.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// QueryClient performs VictoriaMetrics/Prometheus queries through a dialer.
// It is built per request from the running shipper (namespace scope + store
// address + tunnel), so no long-lived state is held outside the shipper.
type QueryClient struct {
	Dialer    dialerAdapter
	StoreNs   string
	StoreName string
	HTTP      *http.Client
}

// dialerAdapter matches proxy.Dialer without importing the package here
// (avoids an internal dependency cycle; the concrete type satisfies it).
type dialerAdapter interface {
	Dial(ctx context.Context, namespace, service string, port int32) (string, error)
	Reset(namespace, service string)
}

// NewQueryClient builds a query client from a running shipper's tunnel.
func NewQueryClient(sh *Shipper) *QueryClient {
	return &QueryClient{
		Dialer:    sh.Dialer,
		StoreNs:   sh.StoreNs,
		StoreName: sh.StoreName,
		HTTP:      &http.Client{Timeout: 10 * time.Second},
	}
}

// Query runs an instant PromQL query against the user's store.
// resp is the VictoriaMetrics JSON envelope ("result" holds the data).
func (q *QueryClient) Query(ctx context.Context, promQL string) (map[string]any, error) {
	return q.do(ctx, "query", url.Values{"query": []string{promQL}})
}

// QueryRange runs a range PromQL query (sparkline data).
func (q *QueryClient) QueryRange(ctx context.Context, promQL string, start, end time.Time, step time.Duration) (map[string]any, error) {
	v := url.Values{
		"query": []string{promQL},
		"start": []string{strconv.FormatInt(start.Unix(), 10)},
		"end":   []string{strconv.FormatInt(end.Unix(), 10)},
		"step":  []string{strconv.FormatInt(int64(step.Seconds()), 10)},
	}
	return q.do(ctx, "query_range", v)
}

func (q *QueryClient) do(ctx context.Context, endpoint string, params url.Values) (map[string]any, error) {
	addr, err := q.Dialer.Dial(ctx, q.StoreNs, q.StoreName, Port)
	if err != nil {
		return nil, fmt.Errorf("dial metrics store: %w", err)
	}
	u := "http://" + addr + "/api/v1/" + endpoint + "?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := q.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("metrics query %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("metrics query %s: status %d: %s", endpoint, resp.StatusCode, string(body))
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode metrics response: %w", err)
	}
	return out, nil
}
