// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package main

import (
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/ai4work/periscope/server/internal/userclusters"
)

// Periscope's own account deploys only in its own namespace; anywhere else the user's
// identity does, so cluster RBAC stays the gate and the platform needs no rights there.
func TestDeployClientFor(t *testing.T) {
	plat, user := fake.NewClientBuilder().Build(), fake.NewClientBuilder().Build()
	uc := &userclusters.Cluster{Client: user}
	api := &apiServer{platClient: plat, toolNS: "periscope"}
	if api.deployClientFor("periscope", uc) != plat {
		t.Error("own namespace: want the platform account")
	}
	if api.deployClientFor("team-a", uc) != user {
		t.Error("user namespace: want the user's identity")
	}
	dev := &apiServer{toolNS: "periscope"} // local dev: no platform account
	if dev.deployClientFor("periscope", uc) != user {
		t.Error("no platform account: want the user's identity")
	}
}
