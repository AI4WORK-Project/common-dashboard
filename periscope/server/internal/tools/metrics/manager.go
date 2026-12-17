// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package metrics

import (
	"sync"
)

// Manager tracks running shippers keyed by user (one per user).
type Manager struct {
	mu       sync.Mutex
	shippers map[string]*Shipper
}

func NewManager() *Manager {
	return &Manager{shippers: map[string]*Shipper{}}
}

func (m *Manager) Start(sh *Shipper) {
	m.mu.Lock()
	if prev, ok := m.shippers[sh.User]; ok {
		close(prev.Stop) // stop the old one (stale namespace list)
	}
	m.shippers[sh.User] = sh
	m.mu.Unlock()
	go sh.run()
}

// StopAll stops all shippers for one user (kubeconfig disconnect).
func (m *Manager) StopAll(user string) {
	m.mu.Lock()
	if sh, ok := m.shippers[user]; ok {
		close(sh.Stop)
		delete(m.shippers, user)
	}
	m.mu.Unlock()
}

// Get returns the running shipper for a user (nil when none). The API
// layer uses it to reach the user's store for on-demand queries — the
// shipper carries the dialer, store address and namespace scope.
func (m *Manager) Get(user string) *Shipper {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.shippers[user]
}

func (m *Manager) Running(user string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.shippers[user]
	return ok
}

// UpdateClusters replaces a running shipper's per-cluster scope (called
// when declarations change — the sample pass rebuilds clients each tick).
func (m *Manager) UpdateClusters(user string, refs []ClusterRef) {
	m.mu.Lock()
	sh, ok := m.shippers[user]
	m.mu.Unlock()
	if !ok {
		return
	}
	sh.Clusters = refs
}
