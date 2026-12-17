// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package diagnostics

import (
	"sync"

	logstool "github.com/ai4work/periscope/server/internal/tools/logs"
)

// Manager tracks the per-user diagnostics stack state: the running
// shipper (one per user — it covers ALL their namespaces) and where the
// stack lives, so toolsStatus and the proxy can resolve it after lazy
// resume. Same shape as the metrics manager.
type Manager struct {
	mu       sync.Mutex
	shippers map[string]*logstool.Shipper
	stackNS  map[string]string // user → namespace the stack was spawned into
}

func NewManager() *Manager {
	return &Manager{
		shippers: map[string]*logstool.Shipper{},
		stackNS:  map[string]string{},
	}
}

// Start runs the user's shipper, replacing any stale one (stale
// namespace list after declarations change).
func (m *Manager) Start(sh *logstool.Shipper) {
	m.mu.Lock()
	if prev, ok := m.shippers[sh.User]; ok {
		close(prev.Stop)
	}
	m.shippers[sh.User] = sh
	m.mu.Unlock()
	sh.Start()
}

// SetStackNS records where the user's stack was spawned.
func (m *Manager) SetStackNS(user, ns string) {
	m.mu.Lock()
	m.stackNS[user] = ns
	m.mu.Unlock()
}

// StackNS returns the recorded stack namespace (may be empty — locate
// falls back to cluster lookups).
func (m *Manager) StackNS(user string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stackNS[user]
}

// LokiTarget returns the running shipper's Loki target (namespace/name).
// The resume + dashboard-refresh paths MUST use this as the source of
// truth: the deploy-time shared-vs-per-user decision can FALL BACK to
// per-user (shared Loki not deployable), and re-deriving it from
// diagSharedMode alone re-pointed the Grafana datasource at the EMPTY
// shared store while the shipper kept pushing to the per-user Loki
// ("No data" in both log windows).
func (m *Manager) LokiTarget(user string) (string, string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sh, ok := m.shippers[user]
	if !ok || sh == nil {
		return "", "", false
	}
	return sh.LokiSvcNamespace, sh.LokiSvcName, true
}

// StopAll stops the shipper for one user (kubeconfig disconnect /
// explicit undeploy).
func (m *Manager) StopAll(user string) {
	m.mu.Lock()
	if sh, ok := m.shippers[user]; ok {
		close(sh.Stop)
		delete(m.shippers, user)
	}
	delete(m.stackNS, user)
	m.mu.Unlock()
}

// Running reports whether the user's shipper is active.
func (m *Manager) Running(user string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.shippers[user]
	return ok
}

// UpdateClusters replaces a running shipper's per-cluster scope live
// (the rescan loop rebuilds its clientsets each cycle) — new
// declarations and newly uploaded clusters are collected without a
// redeploy.
func (m *Manager) UpdateClusters(user string, refs []logstool.ClusterRef) {
	m.mu.Lock()
	if sh, ok := m.shippers[user]; ok {
		sh.Clusters = refs
	}
	m.mu.Unlock()
}
