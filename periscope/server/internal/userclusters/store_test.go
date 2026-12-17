// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package userclusters

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// fakeAPIServer: discovery answers, SSAR creation fails — the exact
// shape of a slow/flaky API server mid-probe (the first-login false
// "can't inspect anything").
func fakeAPIServer(ssarStatus int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/version":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"major":"1","minor":"30","gitVersion":"v1.30.0"}`))
		default:
			w.WriteHeader(ssarStatus)
		}
	}))
}

func clientsetFor(t *testing.T, ts *httptest.Server) *kubernetes.Clientset {
	t.Helper()
	cfg := &rest.Config{Host: ts.URL, Timeout: 5 * time.Second}
	kcs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatalf("clientset: %v", err)
	}
	return kcs
}

// TestEvaluateAccessDegradedNotDenied: when SSAR probes ERROR, the
// report must be marked Degraded (not silently cached as "no
// permissions") — an errored probe is inconclusive, not a denial.
func TestEvaluateAccessDegradedNotDenied(t *testing.T) {
	r := &Registry{candidates: []string{"team-a"}}
	ts := fakeAPIServer(http.StatusInternalServerError)
	defer ts.Close()

	rep := r.evaluateAccess(context.Background(), clientsetFor(t, ts))
	if rep.CanListWorkloads {
		t.Errorf("failing probes must not grant access")
	}
	if !rep.Degraded {
		t.Errorf("failing probes must mark the report Degraded (the old code cached them as real denials)")
	}
	if rep.Detail == "" {
		t.Errorf("degraded reports must explain themselves")
	}
}

// TestEvaluateAccessDeniedIsDefinitive: clean SSAR denials must NOT be
// marked degraded — a genuine "no permissions" stays a genuine negative.
func TestEvaluateAccessDeniedIsDefinitive(t *testing.T) {
	r := &Registry{candidates: []string{"team-a"}}
	ts := fakeAPIServer(http.StatusOK)
	defer ts.Close()
	// the fake answers 200 with an empty body for SSARs — decode fails?
	// serve a minimal valid SSAR instead:
	ts.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.URL.Path == "/version":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"major":"1","minor":"30"}`))
		case req.Method == http.MethodPost && req.URL.Path == "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":{"allowed":false,"denied":true,"reason":"RBAC: denied"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	rep := r.evaluateAccess(context.Background(), clientsetFor(t, ts))
	if rep.CanListWorkloads || rep.Degraded {
		t.Errorf("clean denials must be definitive (workloads=%v degraded=%v)", rep.CanListWorkloads, rep.Degraded)
	}
	if rep.Detail == "" {
		t.Errorf("denied reports must carry the admin checklist explanation")
	}
}
