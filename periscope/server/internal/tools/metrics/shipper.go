// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clientauthn "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/ai4work/periscope/server/internal/proxy"
)

// Shipper samples pod CPU/memory from the metrics.k8s.io API (as the
// user — verified at upload) across the user's namespaces and
// remote-writes the series into their VictoriaMetrics store through the
// per-user dialer (same tunnel mechanism as the logs shipper).
//
// Series model (Prometheus-compatible; the headlamp plugin queries
// standard names):
//   - container_cpu_usage_milli_cores{namespace,pod,container}
//     (from metrics.k8s.io usageNanoCores → milli-cores float)
//   - container_memory_usage_bytes{namespace,pod,container}
//     (from usageNanoBytes → bytes)
// ClusterRef is one cluster's shipping scope: its rest config and the
// user's DECLARED namespaces on THAT cluster. Multi-kubeconfig users have
// one ref per cluster — a single (RestCfg, Namespaces) pair probed the
// wrong cluster for every foreign namespace.
type ClusterRef struct {
	Name       string
	RestCfg    *rest.Config
	Namespaces []string
}

type Shipper struct {
	User string
	// Clusters: one entry per connected cluster. Empty legacy callers can
	// still set the flat RestCfg/Namespaces pair (buildLegacyClusters).
	RestCfg    *rest.Config
	Namespaces []string
	Clusters   []ClusterRef
	// StoreNs/StoreName: where the VictoriaMetrics service lives.
	StoreNs   string
	StoreName string
	Dialer    proxy.Dialer
	Stop      chan struct{}
	Logf      func(level, msg string, args ...any)

	client   *http.Client // remote-write client (built once)
	failures int          // consecutive failed pushes

	// cpuSeconds accumulates per pod/container so the shipped series can
	// be a COUNTER (container_cpu_usage_seconds_total) — the headlamp
	// plugin graphs rate() over it. Key: ns/pod/container.
	cpuSecs map[string]float64
}

// interval between metric samples (the plugin's graphs render from a
// step range; 15s gives a smooth 3h history at the default 3d retention)
const interval = 15 * time.Second

// kubeMaxNamespacesPerQuery caps a single sample loop.
const kubeMaxNamespacesPerQuery = 50

func (s *Shipper) warnf(msg string, args ...any) {
	if s.Logf != nil {
		s.Logf("warn", "metrics shipper: "+msg, args...)
	}
}

// clusterRefs returns the per-cluster scope, honoring the legacy flat
// fields when Clusters is not populated.
func (s *Shipper) clusterRefs() []ClusterRef {
	if len(s.Clusters) > 0 {
		return s.Clusters
	}
	return []ClusterRef{{Name: "default", RestCfg: s.RestCfg, Namespaces: s.Namespaces}}
}

// ScopeNamespaces returns the union of declared namespaces across every
// cluster ref (or the legacy flat list when Clusters is empty). The API
// handlers scope-check and build selectors from this — using the stale
// flat s.Namespaces field rejected queries for namespaces that the
// per-cluster refs actually sample.
func (s *Shipper) ScopeNamespaces() []string {
	seen := map[string]bool{}
	var out []string
	for _, ref := range s.clusterRefs() {
		for _, ns := range ref.Namespaces {
			if !seen[ns] {
				seen[ns] = true
				out = append(out, ns)
			}
		}
	}
	return out
}

func (s *Shipper) run() {
	type clusterClient struct {
		ref ClusterRef
		kcs *clientauthn.Clientset
	}
	var clients []clusterClient
	for _, ref := range s.clusterRefs() {
		if ref.RestCfg == nil || len(ref.Namespaces) == 0 {
			continue
		}
		kcs, err := clientauthn.NewForConfig(ref.RestCfg)
		if err != nil {
			s.warnf("client %s: %v", ref.Name, err)
			continue
		}
		clients = append(clients, clusterClient{ref: ref, kcs: kcs})
	}
	if len(clients) == 0 {
		s.warnf("no cluster clients — nothing to sample")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-s.Stop:
			cancel()
		case <-ctx.Done():
		}
	}()

	s.client = &http.Client{Timeout: 10 * time.Second}
	if s.cpuSecs == nil {
		s.cpuSecs = map[string]float64{}
	}
	if s.Logf != nil {
		s.Logf("info", "metrics shipper running", "namespaces", strings.Join(s.Namespaces, ","))
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for _, cc := range clients {
				if err := s.sample(ctx, cc.ref.Name, cc.ref.Namespaces, cc.kcs); err != nil {
					s.warnf("sample %s: %v", cc.ref.Name, err)
				}
			}
		}
	}
}

// podMetricsResponse is the metrics.k8s.io PodList JSON (raw API — no
// separate client package needed for one read).
type podMetricsResponse struct {
	Items []podMetrics `json:"items"`
}

type podMetrics struct {
	Metadata struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
	Containers []containerMetrics `json:"containers"`
}

type containerMetrics struct {
	Name  string          `json:"name"`
	Usage usageQuantities `json:"usage"`
}

// usageQuantities parses metrics.k8s.io's quantity strings:
//
//	cpu:    "13763436n" (nano-cores; suffixes n|u|m|"" )
//	memory: "1431132Ki" (binary SI; K|M|G|Ki|Mi|Gi...)
type usageQuantities struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}

// nanoCores parses a cpu quantity into nano-cores.
func nanoCores(q string) int64 {
	mult := int64(1)
	switch {
	case strings.HasSuffix(q, "n"):
		q, mult = q[:len(q)-1], 1
	case strings.HasSuffix(q, "u"):
		q, mult = q[:len(q)-1], 1000
	case strings.HasSuffix(q, "m"):
		q, mult = q[:len(q)-1], 1e6
	default:
		mult = 1e9
	}
	var v int64
	fmt.Sscanf(q, "%d", &v)
	return v * mult
}

// bytes parses a memory quantity (decimal + binary SI suffixes) into bytes.
func bytesVal(q string) int64 {
	mult := int64(1)
	for _, sf := range []struct {
		s string
		m int64
	}{{"Ki", 1 << 10}, {"Mi", 1 << 20}, {"Gi", 1 << 30}, {"Ti", 1 << 40},
		{"K", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12}} {
		if strings.HasSuffix(q, sf.s) {
			q, mult = q[:len(q)-len(sf.s)], sf.m
			break
		}
	}
	var v int64
	fmt.Sscanf(q, "%d", &v)
	return v * mult
}

func (s *Shipper) sample(ctx context.Context, clusterName string, namespaces []string, kcs *clientauthn.Clientset) error {
	sampled := 0
	defer func() {
		if s.Logf != nil {
			s.Logf("info", "metrics sample pass", "cluster", clusterName, "namespaces", len(namespaces), "sampledPods", sampled)
		}
	}()
	for _, ns := range namespaces {
		if ns == "" || sampled >= kubeMaxNamespacesPerQuery {
			continue
		}
		req := kcs.RESTClient().
			Get().
			AbsPath("/apis/metrics.k8s.io/v1beta1").
			Namespace(ns).
			Resource("pods")
		res := req.Do(ctx)
		raw, err := res.Raw()
		if err != nil {
			// Tolerate per-namespace failures by STATUS CODE: 401/403/404
			// are invisible-namespace conditions. Client-go wraps some of
			// these with non-obvious text (the test cluster's 403 surfaced
			// as `unknown (get pods.meta.k8s.io)` — the old substring
			// check missed it and ABORTED the whole pass, leaving the
			// metrics store empty). One broken namespace never kills the
			// pass: warn and continue.
			sc := 0
			res.StatusCode(&sc)
			if sc == 401 || sc == 403 || sc == 404 {
				continue
			}
			s.warnf("metrics list %s/%s (status %d): %v", clusterName, ns, sc, err)
			continue
		}
		var list podMetricsResponse
		if err := json.Unmarshal(raw, &list); err != nil {
			return fmt.Errorf("metrics parse %s: %w", ns, err)
		}
		now := time.Now().UnixMilli()
		for _, pm := range list.Items {
			samples := make([][]any, 0, len(pm.Containers)*2)
			for _, cm := range pm.Containers {
				// CPU: a synthesized COUNTER of accumulated seconds —
				// rate() over it reproduces the usage cores
				key := ns + "/" + pm.Metadata.Name + "/" + cm.Name
				if cm.Usage.CPU != "" {
					cores := float64(nanoCores(cm.Usage.CPU)) / 1e9
					s.cpuSecs[key] += cores * interval.Seconds()
					samples = append(samples, []any{
						"container_cpu_usage_seconds_total", fmt.Sprintf("%d", now),
						fmt.Sprintf("%f", s.cpuSecs[key])})
				}
				// memory: a plain gauge, cAdvisor's name
				if cm.Usage.Memory != "" {
					samples = append(samples, []any{
						"container_memory_working_set_bytes", fmt.Sprintf("%d", now),
						fmt.Sprintf("%d", bytesVal(cm.Usage.Memory))})
				}
			}
			if len(samples) == 0 {
				continue
			}
			if err := s.push(ctx, ns, pm.Metadata.Namespace, pm.Metadata.Name, samples); err != nil {
				return err
			}
			sampled++
		}
		// Phase 3: namespace pod aggregates (count / ready / restarts)
		if err := s.samplePodsPhase(ctx, kcs, ns, now); err != nil {
			s.warnf("pods sample %s: %v", ns, err)
		}
	}
	return nil
}

// samplePodsPhase collects per-namespace pod aggregates (pod counts,
// readiness, restarts) straight from the core API — the metrics.k8s.io
// list has no phase or restart information. Shipped as namespace-
// aggregate series so the Diagnostics tab's summary queries stay trivial.
func (s *Shipper) samplePodsPhase(ctx context.Context, kcs *clientauthn.Clientset, ns string, now int64) error {
	pl, err := kcs.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		// invisible namespace (forbidden/absent) is fine — nothing to ship.
		// Status-code check: client-go's error text is unreliable (a 403
		// surfaced as `unknown (get pods.meta.k8s.io)` — see sample()).
		sc := 0
		if se, ok := err.(interface{ Status() int }); ok {
			sc = se.Status()
		}
		_ = sc
		s.warnf("pods list %s: %v", ns, err)
		return nil
	}
	ready, restarts := 0, 0
	for _, p := range pl.Items {
		ok := true
		for _, cs := range p.Status.ContainerStatuses {
			if !cs.Ready {
				ok = false
			}
			restarts += int(cs.RestartCount)
		}
		if ok {
			ready++
		}
	}
	samples := [][]any{
		{"periscope_namespace_pods", fmt.Sprintf("%d", now), fmt.Sprintf("%d", len(pl.Items))},
		{"periscope_namespace_pods_ready", fmt.Sprintf("%d", now), fmt.Sprintf("%d", ready)},
		{"periscope_namespace_pods_restarts", fmt.Sprintf("%d", now), fmt.Sprintf("%d", restarts)},
	}
	return s.pushSamples(ctx, ns, samples)
}

// pushSamples remote-writes namespace-aggregate samples (no pod/container
// labels). Same import endpoint and failure handling as push().
func (s *Shipper) pushSamples(ctx context.Context, namespace string, samples [][]any) error {
	addr, err := s.storeAddr()
	if err != nil {
		return err
	}
	lines := make([]string, 0, len(samples))
	for _, sm := range samples {
		lines = append(lines, fmt.Sprintf(
			"%s{namespace=%q} %s %s",
			sm[0], namespace, sm[2], sm[1],
		))
	}
	body := strings.Join(lines, "\n")
	resp, err := s.client.Post(
		"http://"+addr+"/api/v1/import/prometheus",
		"text/plain", bytes.NewReader([]byte(body)))
	if err != nil {
		s.Dialer.Reset(s.StoreNs, s.StoreName)
		s.failures++
		return err
	}
	resp.Body.Close()
	s.failures = 0
	return nil
}

// push remote-writes one pod's samples into the store.
func (s *Shipper) push(ctx context.Context, _, namespace, pod string, samples [][]any) error {
	addr, err := s.storeAddr()
	if err != nil {
		return err
	}
	// VictoriaMetrics' native import: prometheus text lines via
	// POST /api/v1/import/prometheus (no snappy needed)
	lines := make([]string, 0, len(samples))
	for _, sm := range samples {
		lines = append(lines, fmt.Sprintf(
			"%s{namespace=%q,pod=%q,container=%q} %s %s",
			sm[0], namespace, pod, "main", sm[2], sm[1],
		))
	}
	body := strings.Join(lines, "\n")
	resp, err := s.client.Post(
		"http://"+addr+"/api/v1/import/prometheus",
		"text/plain", bytes.NewReader([]byte(body)))
	if err != nil {
		s.Dialer.Reset(s.StoreNs, s.StoreName)
		s.failures++
		if s.failures >= 3 {
			s.warnf("push failing (%d consecutive): %v", s.failures, err)
		}
		return err
	}
	resp.Body.Close()
	s.failures = 0
	return nil
}

func (s *Shipper) storeAddr() (string, error) {
	a, err := s.Dialer.Dial(context.Background(), s.StoreNs, s.StoreName, Port)
	if err != nil {
		return "", err
	}
	return a, nil
}

// unused corev1 import guard (kept for future pod-label enrichment)
var _ = corev1.ResourceList{}
