// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package diagnostics

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// TenantStore persists per-user Loki tenant IDs SERVER-SIDE: the server
// is the only reader/writer (it pushes under the tenant and provisions
// the Grafana datasource, both in-process), so a file under the server's
// data dir (the PVC) is enough. This deliberately avoids the earlier
// in-cluster Secret: org RBAC commonly restricts secret GET to named
// resources (resourceNames), which made the Secret-backed store
// unreadable back even when creatable. File-backed = no RBAC dependency,
// survives restarts.
type TenantStore struct {
	mu   sync.Mutex
	path string
	ids  map[string]string
}

// NewTenantStore loads (or initializes) the store at path.
func NewTenantStore(path string) (*TenantStore, error) {
	t := &TenantStore{path: path, ids: map[string]string{}}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &t.ids); err != nil {
			return nil, fmt.Errorf("tenant store %s: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("tenant store %s: %w", path, err)
	}
	return t, nil
}

// Get returns the user's tenant ID, creating and persisting one
// (unguessable random 128-bit hex) when absent.
func (t *TenantStore) Get(user string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if id, ok := t.ids[user]; ok && id != "" {
		return id, nil
	}
	id, err := newTenantID()
	if err != nil {
		return "", err
	}
	t.ids[user] = id
	if err := t.persistLocked(); err != nil {
		delete(t.ids, user) // don't keep an unpersisted id in memory
		return "", err
	}
	return id, nil
}

func (t *TenantStore) persistLocked() error {
	b, err := json.Marshal(t.ids)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(t.path), 0o700); err != nil {
		return err
	}
	// 0600: the file holds tenant capability values (same posture as the
	// stored kubeconfigs)
	tmp := t.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, t.path)
}

func newTenantID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("tenant id entropy: %w", err)
	}
	return hex.EncodeToString(b), nil
}
