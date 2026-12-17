// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package discovery loads the Periscope discovery config file (shortcut
// ledger #1: the file is the authoritative discovery source for the MVP)
// and probes Kubernetes namespaces for known tool workloads.
package discovery

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Environment values that gate admin-UI companion spawning (companion doc
// §34: production namespaces must not receive admin UIs merely because a
// database exists).
const (
	EnvDevelopment = "development"
	EnvProduction  = "production"
)

// Hint is an explicit, authoritative discovery entry from the config file.
type Hint struct {
	Type              string `yaml:"type"`
	Service           string `yaml:"service"`
	Port              int32  `yaml:"port"`
	CredentialsSecret string `yaml:"credentialsSecret"`
}

// NamespaceEntry is one namespace in the discovery config.
type NamespaceEntry struct {
	Name         string `yaml:"name"`
	Environment  string `yaml:"environment"`
	AllowAdminUI bool   `yaml:"allowAdminUI"` // explicit opt-in for production
	Hints        []Hint `yaml:"hints"`
}

// Config is the parsed config file.
type Config struct {
	Namespaces []NamespaceEntry `yaml:"namespaces"`
	Auth       AuthConfig       `yaml:"auth"`
	Grants     []Grant          `yaml:"grants"`
}

func (c *Config) ConfigCandidates() []string {
	names := make([]string, len(c.Namespaces))
	for i, ns := range c.Namespaces {
		names[i] = ns.Name
	}
	return names
}

// AuthConfig configures the OIDC identity provider (Keycloak). When
// disabled, the demo session login remains available (shortcut ledger —
// this only exists so the prototype runs without Keycloak; the real
// deployment has auth enabled).
type AuthConfig struct {
	Enabled bool   `yaml:"enabled"`
	Issuer  string `yaml:"issuer"` // external issuer (browser-facing; == token iss claim)
	// IssuerInternal: optional in-cluster discovery base (service DNS) for
	// when the external host is unreachable from the server's pod (chart mode).
	IssuerInternal string `yaml:"issuerInternal"`
	ClientID       string `yaml:"clientID"`
	ClientSecret   string `yaml:"clientSecret"`
	AdminGroup     string `yaml:"adminGroup"` // e.g. role:admin (spec D36)
}

// Human roles (spec §7.1). Ranked for delegation and comparison.
type Role string

const (
	RoleNone       Role = ""
	RoleViewer     Role = "viewer"
	RoleDeveloper  Role = "developer"
	RoleMaintainer Role = "maintainer"
	RoleAdmin      Role = "admin"
)

var roleRank = map[Role]int{
	RoleNone: 0, RoleViewer: 1, RoleDeveloper: 2, RoleMaintainer: 3, RoleAdmin: 4,
}

// Rank returns the ordering rank of a role.
func (r Role) Rank() int { return roleRank[r] }

// AtLeast reports whether r carries at least min's privileges.
func (r Role) AtLeast(min Role) bool { return r.Rank() >= min.Rank() }

// Grant is a deny-by-default permission: (user-or-group, namespace, role)
// — spec D28/D29. Namespaces stand in for instances in the MVP; the
// grant TABLE moves to platform Postgres with the real deployment
// (config file is the MVP shortcut, ledger #1).
type Grant struct {
	User      string `yaml:"user,omitempty"`
	Group     string `yaml:"group,omitempty"`
	Namespace string `yaml:"namespace"`
	Role      Role   `yaml:"role"`
}

// AdminUIAllowed reports whether admin-UI companions may be spawned in the
// namespace: yes unless the environment is production without explicit
// opt-in. This is the concrete A2 precursor (see mvp-plan.md v3).
func (n NamespaceEntry) AdminUIAllowed() bool {
	if n.Environment == EnvProduction {
		return n.AllowAdminUI
	}
	return true
}

// LoadConfig reads and validates a config file.
func LoadConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid config %s: %w", path, err)
	}
	return &cfg, nil
}

func (c *Config) validate() error {
	seen := map[string]bool{}
	for _, ns := range c.Namespaces {
		if ns.Name == "" {
			return fmt.Errorf("namespace with empty name")
		}
		if seen[ns.Name] {
			return fmt.Errorf("duplicate namespace %q", ns.Name)
		}
		seen[ns.Name] = true
		for i, h := range ns.Hints {
			if h.Type == "" || h.Service == "" || h.Port == 0 {
				return fmt.Errorf("namespace %q hint %d: type, service and port are required", ns.Name, i)
			}
		}
	}
	return nil
}

// Entry returns the config entry for a namespace, or a zero entry with
// development defaults if the namespace is not listed.
func (c *Config) Entry(name string) NamespaceEntry {
	for _, ns := range c.Namespaces {
		if ns.Name == name {
			return ns
		}
	}
	return NamespaceEntry{Name: name, Environment: EnvDevelopment}
}
