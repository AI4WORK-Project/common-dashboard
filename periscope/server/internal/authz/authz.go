// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package authz resolves platform-level facts from the authenticated
// identity. Since the bring-your-own-access model (user-uploaded
// kubeconfigs), per-namespace authorization is the kubeconfig's own
// cluster RBAC — the spec D28 grant table is consciously deferred until
// a shared-cluster mode returns (README ledger 4b). What remains here:
// the bootstrap-admin marker (D36 — role:admin membership, audited).
package authz

import (
	"github.com/ai4work/periscope/server/internal/discovery"
)

// Subject is the authenticated user: username + IdP groups.
type Subject struct {
	Username string
	Groups   []string
}

// Resolver evaluates platform-level role facts.
type Resolver struct {
	adminGroup string
}

func New(cfg *discovery.Config) *Resolver {
	return &Resolver{adminGroup: cfg.Auth.AdminGroup}
}

// IsAdmin reports bootstrap-admin membership (spec D36): members see
// everything across all users/clusters once platform administration
// screens exist. Logins are audited (admin-elevation).
func (r *Resolver) IsAdmin(s Subject) bool {
	for _, g := range s.Groups {
		if g == "/"+r.adminGroup || g == r.adminGroup {
			return true
		}
	}
	return false
}
