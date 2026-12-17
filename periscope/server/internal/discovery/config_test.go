// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package discovery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(`
namespaces:
  - name: orders-dev
    environment: development
    hints:
      - type: mongodb
        service: mongodb
        port: 27017
        credentialsSecret: mongodb-credentials
  - name: orders-prod
    environment: production
`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(cfg.Namespaces) != 2 {
		t.Fatalf("want 2 namespaces, got %d", len(cfg.Namespaces))
	}
	dev := cfg.Entry("orders-dev")
	if !dev.AdminUIAllowed() {
		t.Error("development namespace should allow admin UI")
	}
	prod := cfg.Entry("orders-prod")
	if prod.AdminUIAllowed() {
		t.Error("production namespace without allowAdminUi must deny admin UI")
	}
	if got := cfg.Entry("unknown-namespace").Environment; got != EnvDevelopment {
		t.Errorf("unlisted namespace: want development default, got %q", got)
	}
}

func TestLoadConfigInvalid(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(path, []byte(`
namespaces:
  - name: ns1
    hints:
      - type: mongodb
        service: "" # missing service
        port: 27017
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("want error for missing service in hint")
	}
}
