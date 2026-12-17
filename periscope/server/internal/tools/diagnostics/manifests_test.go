// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package diagnostics

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	"github.com/ai4work/periscope/server/internal/providers"
)

func TestBuildLokiShared(t *testing.T) {
	objs := BuildLoki("periscope")
	if len(objs) != 3 {
		t.Fatalf("BuildLoki returned %d objects, want 3 (CM/Dep/Svc)", len(objs))
	}
	for _, o := range objs {
		meta := o.(metav1.Object)
		if meta.GetName() != SharedLokiName {
			t.Errorf("shared loki object named %s, want %s", meta.GetName(), SharedLokiName)
		}
		if meta.GetNamespace() != "periscope" {
			t.Errorf("object in ns %s, want periscope", meta.GetNamespace())
		}
		// deliberately NOT a diagnostics companion: the proxy must never
		// route /plugins/diagnostics to the shared store
		if meta.GetLabels()[providers.LabelProvider] == ProviderType {
			t.Errorf("shared loki must not carry the diagnostics provider label")
		}
	}
	cm := objs[0].(*corev1.ConfigMap)
	var cfg map[string]any
	if err := yaml.Unmarshal([]byte(cm.Data["loki.yaml"]), &cfg); err != nil {
		t.Fatalf("loki config invalid YAML: %v", err)
	}
	if cfg["auth_enabled"] != true {
		t.Errorf("shared Loki must be multitenant (auth_enabled: true)")
	}
	limits := cfg["limits_config"].(map[string]any)
	if limits["retention_period"] != "72h" {
		t.Errorf("retention_period = %v, want 72h", limits["retention_period"])
	}
}

func TestBuildLokiForUser(t *testing.T) {
	user := "Demo.User@example.com"
	objs := BuildLokiForUser("test-ns", user)
	if len(objs) != 3 {
		t.Fatalf("BuildLokiForUser returned %d objects, want 3", len(objs))
	}
	for _, o := range objs {
		meta := o.(metav1.Object)
		if meta.GetName() != LokiName(user) {
			t.Errorf("object named %s, want %s", meta.GetName(), LokiName(user))
		}
		if meta.GetLabels()[providers.LabelProvider] != ProviderType {
			t.Errorf("per-user loki missing provider label")
		}
		if meta.GetLabels()["periscope.example.com/user"] == "" {
			t.Errorf("per-user loki missing user label")
		}
	}
}

func TestBuildGrafanaTenantDatasource(t *testing.T) {
	user := "demo"
	lokiURL := LokiServiceURL("periscope", SharedLokiName)
	tenant := "0123abcd0123abcd0123abcd0123abcd"
	namespaces := []string{"team-a", "team-b"}
	objs := BuildGrafana("test-ns", user, lokiURL, tenant, namespaces)
	if len(objs) != 3 {
		t.Fatalf("BuildGrafana returned %d objects, want 3 (CM/Dep/Svc)", len(objs))
	}
	cm := objs[0].(*corev1.ConfigMap)
	ds := cm.Data["datasources.yaml"]
	if !strings.Contains(ds, lokiURL) {
		t.Errorf("datasource URL %s missing", lokiURL)
	}
	if !strings.Contains(ds, "X-Scope-OrgID") || !strings.Contains(ds, tenant) {
		t.Errorf("datasource must carry the tenant header; got:\n%s", ds)
	}
	var svc *corev1.Service
	for _, o := range objs {
		if s, ok := o.(*corev1.Service); ok {
			svc = s
		}
	}
	if svc == nil || svc.Labels[providers.LabelCompanion] != "admin-ui" {
		t.Errorf("grafana service missing admin-ui companion label")
	}
	dep := objs[1].(*appsv1.Deployment)
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "GF_SERVER_ROOT_URL" && !strings.Contains(e.Value, "/plugins/diagnostics/test-ns") {
			t.Errorf("ROOT_URL must embed the proxy prefix + namespace, got %q", e.Value)
		}
	}
}

// TestDashboardNamespaceFilter: the namespace variable is a CUSTOM
// variable over the user's access list, "All" compiles to a regex of
// exactly those namespaces, and no `.*` drift is possible.
func TestDashboardNamespaceFilter(t *testing.T) {
	dash := dashboardJSON([]string{"team-a", "team-b"})
	var d struct {
		Templating struct {
			List []struct {
				Name     string `json:"name"`
				Type     string `json:"type"`
				AllValue string `json:"allValue"`
				Multi    bool   `json:"multi"`
				Query    string `json:"query"`
				Options  []struct {
					Text  string `json:"text"`
					Value string `json:"value"`
				} `json:"options"`
			} `json:"list"`
		} `json:"templating"`
	}
	if err := json.Unmarshal([]byte(dash), &d); err != nil {
		t.Fatalf("dashboard JSON invalid: %v", err)
	}
	if len(d.Templating.List) != 1 {
		t.Fatalf("expected 1 template variable, got %d", len(d.Templating.List))
	}
	v := d.Templating.List[0]
	if v.Name != "namespace" || v.Type != "custom" {
		t.Errorf("variable = %s/%s, want namespace/custom", v.Name, v.Type)
	}
	if v.Query != "" {
		t.Errorf("custom variable must not carry a label_values query (it would list store contents, not the access list)")
	}
	if v.AllValue != "team-a|team-b" {
		t.Errorf("All must match exactly the access list, got %q", v.AllValue)
	}
	have := map[string]bool{}
	for _, o := range v.Options {
		have[o.Value] = true
	}
	for _, ns := range []string{"$__all", "team-a", "team-b"} {
		if !have[ns] {
			t.Errorf("variable option %q missing", ns)
		}
	}
	if have["team-c"] {
		t.Errorf("variable must not offer namespaces outside the access list")
	}
	// wildcard drift check: even a namespace that exists in the store but
	// was never accessible must not be selectable
	if strings.Contains(v.AllValue, ".*") {
		t.Errorf("allValue must not be a wildcard")
	}
}

func TestDashboardJSONIsValid(t *testing.T) {
	var d map[string]any
	if err := json.Unmarshal([]byte(dashboardJSON([]string{"demo-ns"})), &d); err != nil {
		t.Fatalf("dashboard JSON invalid: %v", err)
	}
	if d["uid"] != "diagnostics" {
		t.Errorf("dashboard uid = %v, want diagnostics", d["uid"])
	}
	panels, _ := d["panels"].([]any)
	if len(panels) != 2 {
		t.Fatalf("dashboard has %d panels, want 2 (all logs + companions)", len(panels))
	}
}

// TestTenantStore: created once, stable across calls, per-user keys
// don't clobber each other, tenant IDs are unguessable, and the store
// survives a reload (restart).
func TestTenantStore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "diag-tenants.json")
	st, err := NewTenantStore(path)
	if err != nil {
		t.Fatalf("NewTenantStore: %v", err)
	}
	alice, err := st.Get("alice@example.com")
	if err != nil {
		t.Fatalf("Get(alice): %v", err)
	}
	if len(alice) != 32 {
		t.Errorf("tenant id length = %d, want 32 hex chars", len(alice))
	}
	again, err := st.Get("alice@example.com")
	if err != nil || again != alice {
		t.Errorf("tenant not stable: %q vs %q (err %v)", again, alice, err)
	}
	bob, err := st.Get("bob")
	if err != nil {
		t.Fatalf("Get(bob): %v", err)
	}
	if bob == alice {
		t.Errorf("distinct users must get distinct tenants")
	}
	if third, _ := st.Get("alice@example.com"); third != alice {
		t.Errorf("alice's tenant lost after bob: %q", third)
	}
	// simulate a server restart: a fresh store from the same file
	st2, err := NewTenantStore(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded, _ := st2.Get("alice@example.com"); reloaded != alice {
		t.Errorf("tenant did not survive restart: %q vs %q", reloaded, alice)
	}
	// unguessability: hex, no username-derived pattern
	if strings.Contains(alice, "alice") || strings.Contains(alice, "-") {
		t.Errorf("tenant id must not derive from the username: %q", alice)
	}
}

func TestSanitizeUserSecretKey(t *testing.T) {
	if sanitizeUser("a.b@x") == "a.b@x" {
		t.Errorf("secret keys must be sanitized (dots/@ are fine in secrets but keep keys uniform)")
	}
}
