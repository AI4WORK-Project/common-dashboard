// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package logs provides the server-side log shipper: it streams
// Kubernetes pod logs (pods/log API — a namespaced permission the
// calling user already has) via the user's own kubeconfig, parses CRI
// log lines and pushes them batched into Loki (the diagnostics stack's
// shared or per-user store) through a per-user dialer. It is the
// ingestion engine behind the Diagnostics page; the legacy per-namespace
// logs tool that once used it is retired.
package logs

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clientauthn "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/ai4work/periscope/server/internal/providers"
	"github.com/ai4work/periscope/server/internal/proxy"
)

// Shipper tails all containers of all pods in its namespace scope and
// pushes lines into the target Loki.
// ClusterRef is one cluster's shipping scope: its rest config and the
// user's DECLARED namespaces on THAT cluster (multi-kubeconfig: foreign
// namespaces probed with the wrong cluster's client are invisible and
// their logs never reach Loki).
type ClusterRef struct {
	Name       string
	RestCfg    *rest.Config
	Namespaces []string
}

type Shipper struct {
	User string
	// Namespace: legacy single-namespace form; Namespaces wins when set.
	Namespace string
	// Namespaces: multi-namespace scope (the diagnostics shipper covers
	// ALL the user's namespaces). Capped at kubeMaxNamespacesPerScan.
	Namespaces []string
	RestCfg    *rest.Config
	// Clusters: one entry per connected cluster (wins over the flat
	// RestCfg/Namespaces pair when populated).
	Clusters []ClusterRef
	// Dialer routes to the Loki service through the user's kubeconfig
	// (port-forward tunnel via their API server, or Service DNS when the
	// Loki cluster is the server's own).
	Dialer proxy.Dialer
	// LokiSvc is the target for the dialer (namespace/name/port of the
	// Loki service created by Build).
	LokiSvcNamespace string
	LokiSvcName      string
	LokiSvcPort      int32
	// TenantID: Loki X-Scope-OrgID for multitenant stores (the shared
	// diagnostics Loki). Empty = single-tenant push. The value is a
	// server-side secret; it never leaves the server process.
	TenantID string
	Stop     chan struct{}
	Logf     func(level, msg string, args ...any)

	pushMu sync.Mutex // guards pusher below (tail goroutines run concurrently)
	pusher *pusherState
}

// kubeMaxNamespacesPerScan caps one shipper's namespace scope (parity
// with the metrics shipper's per-query cap).
const kubeMaxNamespacesPerScan = 50

// pushHorizon bounds how old an entry may be when pushed (see push()).
const pushHorizon = 5 * time.Minute

// scope returns the namespaces to tail (multi-namespace form wins).
func (s *Shipper) scope() []string {
	if len(s.Namespaces) > 0 {
		if len(s.Namespaces) > kubeMaxNamespacesPerScan {
			return s.Namespaces[:kubeMaxNamespacesPerScan]
		}
		return s.Namespaces
	}
	return []string{s.Namespace}
}

type streamKey struct {
	podUID    string
	container string
}

// Start launches the shipper loop (exported so cross-package managers
// — the diagnostics stack — can run logs shippers keyed per user).
func (s *Shipper) Start() { go s.run() }

// clusterRefs returns the per-cluster scope, honoring the legacy flat
// fields when Clusters is not populated.
func (s *Shipper) clusterRefs() []ClusterRef {
	if len(s.Clusters) > 0 {
		return s.Clusters
	}
	return []ClusterRef{{Name: "default", RestCfg: s.RestCfg, Namespaces: s.Namespaces}}
}

func (s *Shipper) run() {
	type clusterClient struct {
		ref ClusterRef
		kcs *clientauthn.Clientset
	}
	buildClients := func() []clusterClient {
		var out []clusterClient
		for _, ref := range s.clusterRefs() {
			if ref.RestCfg == nil || len(ref.Namespaces) == 0 {
				continue
			}
			kcs, err := clientauthn.NewForConfig(ref.RestCfg)
			if err != nil {
				s.warnf("shipper client %s: %v", ref.Name, err)
				continue
			}
			out = append(out, clusterClient{ref: ref, kcs: kcs})
		}
		return out
	}
	clients := buildClients()
	if len(clients) == 0 {
		s.warnf("shipper: no cluster clients — nothing to tail")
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

	var mu sync.Mutex // guards tailed
	tailed := map[streamKey]bool{}

	rescan := func() error {
		clients = buildClients() // declarations may have changed (new kubeconfig)
		for _, cc := range clients {
			for _, ns := range cc.ref.Namespaces {
				pods, err := cc.kcs.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
				if err != nil {
					continue // forbidden/absent namespace — invisible, not fatal
				}
				for i := range pods.Items {
					pod := &pods.Items[i]
					for _, c := range pod.Spec.Containers {
						sk := streamKey{podUID: string(pod.UID), container: c.Name}
						mu.Lock()
						already := tailed[sk]
						mu.Unlock()
						if already {
							continue
						}
						mu.Lock()
						tailed[sk] = true
						mu.Unlock()
						go s.tail(ctx, cc.kcs, pod, c.Name, &mu, tailed)
					}
				}
			}
		}
		return nil
	}

	if err := rescan(); err != nil {
		s.warnf("shipper initial pod list: %v", err)
	}
	rescanT := time.NewTicker(30 * time.Second)
	flushT := time.NewTicker(2 * time.Second) // flush partial batches
	defer rescanT.Stop()
	defer flushT.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-rescanT.C:
			if err := rescan(); err != nil {
				s.warnf("shipper rescan: %v", err)
			}
		case <-flushT.C:
			s.pushMu.Lock()
			if s.pusher != nil {
				s.pusher.flushLocked(s)
			}
			s.pushMu.Unlock()
		}
	}
}

// tail follows one container's log stream (reconnecting on end/error),
// parsing CRI lines and batching them into Loki.
func (s *Shipper) tail(ctx context.Context, kcs *clientauthn.Clientset, pod *corev1.Pod, container string, mu *sync.Mutex, tailed map[streamKey]bool) {
	labels := map[string]string{
		"namespace": pod.Namespace,
		"pod":       pod.Name,
		"container": container,
		"job":       "periscope-logs",
	}
	// Periscope-deployed companions carry the provider label — surface it
	// as a low-cardinality `companion` stream label so the Diagnostics
	// view can scope to "tools deployed by Periscope" without narrowing
	// what ships. Everything else keeps only the base labels.
	if p := pod.Labels[providers.LabelProvider]; p != "" {
		labels["companion"] = p
	}
	key := streamKey{podUID: string(pod.UID), container: container}

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		opts := &corev1.PodLogOptions{
			Container:  container,
			Follow:     true,
			Timestamps: true,
			// Start from the recent tail, NOT the head of the log file:
			// a bare Follow read replays the container's whole current log
			// file, and old lines 400 the WHOLE Loki push batch ("entry too
			// far behind"). The diagnostics shipper is live-tailing; history belongs
			// to the data plane. push() also drops stale lines defensively.
			SinceSeconds: int64Ptr(60),
		}
		stream, err := kcs.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, opts).Stream(ctx)
		if err != nil {
			s.warnf("shipper log stream %s/%s: %v", pod.Name, container, err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}
		scanner := bufio.NewScanner(stream)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			ts, msg := parseLine(scanner.Text())
			s.push(labels, ts, msg)
		}
		stream.Close()
		// stream ended (pod restart / log rotation) — reconnect
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		_ = key
		_ = mu
		_ = tailed
	}
}

// parseLine handles the CRI format "<rfc3339nano> <stream> <F|P> <msg>"
// (Timestamps=true) with a plain-line fallback.
func parseLine(line string) (int64, string) {
	parts := strings.SplitN(line, " ", 4)
	if len(parts) == 4 {
		if ts, err := time.Parse(time.RFC3339Nano, parts[0]); err == nil {
			if parts[1] == "stdout" || parts[1] == "stderr" {
				if parts[2] == "F" || parts[2] == "P" {
					return ts.UnixNano(), parts[3]
				}
			}
			return ts.UnixNano(), strings.Join(parts[1:], " ")
		}
	}
	return time.Now().UnixNano(), line
}

// --- batched Loki push --------------------------------------------------------

type pusherState struct {
	addr     string // host:port of Loki (dialed; re-dialed on failure)
	client   *http.Client
	batch    map[string][]lokiValue // labels-key -> values
	failures map[string]int         // consecutive failed flushes per batch
}

type lokiValue [2]string // timestamp-ns string, line

func newPusher() *pusherState {
	return &pusherState{
		client:   &http.Client{Timeout: 10 * time.Second},
		batch:    map[string][]lokiValue{},
		failures: map[string]int{},
	}
}

func (s *Shipper) push(labels map[string]string, ts int64, msg string) {
	// push horizon: entries older than this are dropped at the source —
	// head-of-file backlog and reconnect gaps must not poison a batch
	// (one stale entry fails the entire Loki push).
	if ts < time.Now().Add(-pushHorizon).UnixNano() {
		return
	}
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	if s.pusher == nil {
		s.pusher = newPusher()
	}
	key := labelsKey(labels)
	s.pusher.batch[key] = append(s.pusher.batch[key], lokiValue{strconv.FormatInt(ts, 10), msg})
	if len(s.pusher.batch[key]) >= 200 {
		s.pusher.flushLocked(s)
	}
}

func labelsKey(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s=%s|", k, labels[k])
	}
	return b.String()
}

// flushLocked sends every pending batch to Loki; called with the
// shipper's pushMu held.
func (p *pusherState) flushLocked(s *Shipper) {
	for key, vals := range p.batch {
		if len(vals) == 0 {
			continue
		}
		// Loki requires per-stream monotonic timestamps: sort ascending.
		sort.Slice(vals, func(i, j int) bool { return vals[i][0] < vals[j][0] })
		labels := parseKey(key)
		payload := map[string]any{
			"streams": []map[string]any{
				{"stream": labels, "values": vals},
			},
		}
		if err := p.send(s, payload); err != nil {
			s.warnf("loki push (%d lines): %v", len(vals), err)
			// keep for ONE retry on the next flush (bounded loss); drop
			// permanently after (MVP accepts log loss over unbounded memory)
			if p.failures[key]++; p.failures[key] >= 2 {
				delete(p.batch, key)
				delete(p.failures, key)
			}
			continue
		}
		delete(p.failures, key)
		delete(p.batch, key)
	}
}

func (p *pusherState) send(s *Shipper, payload map[string]any) error {
	addr := p.addr
	if addr == "" {
		a, err := s.dialLoki()
		if err != nil {
			return err
		}
		addr = a
		p.addr = addr
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequest("POST", "http://"+addr+"/loki/api/v1/push", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if s.TenantID != "" {
		req.Header.Set("X-Scope-OrgID", s.TenantID)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		// tunnel/conn failure: drop the cached address + tunnel, redial next time
		p.addr = ""
		s.Dialer.Reset(s.LokiSvcNamespace, s.LokiSvcName)
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return fmt.Errorf("loki %d: %s", resp.StatusCode, b)
	}
	return nil
}

func (s *Shipper) dialLoki() (string, error) {
	return s.Dialer.Dial(context.Background(), s.LokiSvcNamespace, s.LokiSvcName, s.LokiSvcPort)
}

func parseKey(key string) map[string]string {
	out := map[string]string{}
	for _, kv := range strings.Split(key, "|") {
		if kv == "" {
			continue
		}
		if i := strings.Index(kv, "="); i > 0 {
			out[kv[:i]] = kv[i+1:]
		}
	}
	return out
}

func int64Ptr(i int64) *int64 { return &i }

func (s *Shipper) warnf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf("warn", fmt.Sprintf(format, args...))
	}
}
