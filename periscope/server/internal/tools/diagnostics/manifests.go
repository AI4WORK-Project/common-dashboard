// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package diagnostics implements the "diagnostics" platform tool (the
// shell's Diagnostics page): container logs for ALL of the user's
// declared/accessible namespaces, fed by the server-side log shipper
// (which streams pods/log AS THE USER — same pipeline as the
// per-namespace logs tool that preceded it). The
// embedded Grafana lands on a provisioned dashboard.
//
// Deployment shapes (docs/diagnostics-design.md, "middle path"):
//   - SHARED (default when the server runs in-cluster and the user's
//     kubeconfig targets the same cluster): ONE multitenant Loki in the
//     platform namespace, shared by all users; each user gets their own
//     Grafana with a provisioned X-Scope-OrgID datasource header. The
//     tenant ID is an unguessable random value persisted server-side —
//     the browser never sees it.
//   - PER-USER (foreign-cluster BYO kubeconfig, or local dev without a
//     platform identity): the complete stack (Loki + Grafana) lives on
//     the USER's cluster, as before — a shared store would be
//     unreachable from there.
//
// In both shapes the ingestion is RBAC-bounded: the shipper reads
// pods/log as the user, so it cannot over-collect.
package diagnostics

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/ai4work/periscope/server/internal/providers"
)

const (
	// ProviderType is the proxy provider id ("diagnostics" →
	// /plugins/diagnostics/{namespace}/...).
	ProviderType = "diagnostics"

	// Images pinned per versions.yaml (same pins as the per-namespace
	// diagnostics stack — one logs stack, two deployment shapes).
	LokiImage    = "grafana/loki:3.4.2"
	GrafanaImage = "grafana/grafana:11.4.0"

	LokiPort    = int32(3100)
	GrafanaPort = int32(3000)

	// SharedLokiName: the platform-namespace multitenant Loki (one for
	// all users). Deliberately NOT labeled as a diagnostics companion —
	// it is platform infrastructure referenced by name, never a proxy
	// route target.
	SharedLokiName = "periscope-diag-loki"
)

// Name returns the deterministic per-user Loki resource name (per-user
// deployment shape only).
func LokiName(user string) string {
	return providers.CompanionName("periscope", "diag-loki-"+sanitizeUser(user))
}

// GrafanaName returns the deterministic per-user Grafana resource name.
func GrafanaName(user string) string {
	return providers.CompanionName("periscope", "diag-grafana-"+sanitizeUser(user))
}

func sanitizeUser(user string) string {
	out := []rune(user)
	for i, r := range out {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
		case r >= 'A' && r <= 'Z':
			out[i] = r + ('a' - 'A')
		default:
			out[i] = '-'
		}
	}
	for len(out) > 0 && out[len(out)-1] == '-' {
		out = out[:len(out)-1]
	}
	for len(out) > 0 && out[0] == '-' {
		out = out[1:]
	}
	return string(out)
}

// Labels returns the per-user stack's label set. The Grafana service
// carries LabelCompanion=admin-ui so the generic label-based companion
// finder can also locate it; the per-user name is what disambiguates
// users sharing a namespace.
func Labels(user string) map[string]string {
	return map[string]string{
		providers.LabelManagedBy:     "periscope",
		providers.LabelProvider:      ProviderType,
		"periscope.example.com/user": sanitizeUser(user),
	}
}

// sharedLokiLabels: platform-infrastructure labels (NOT a diagnostics
// companion — the proxy must never route /plugins/diagnostics to it).
func sharedLokiLabels() map[string]string {
	return map[string]string{
		providers.LabelManagedBy:          "periscope",
		"periscope.example.com/component": "diagnostics-loki",
	}
}

// LokiConfig returns the Loki YAML. auth_enabled is TRUE in both shapes:
// every store is multitenant, every push and query carries the user's
// X-Scope-OrgID (the pusher and the Grafana datasource both set it).
func lokiConfig() string {
	return `auth_enabled: true
server:
  http_listen_port: 3100
common:
  path_prefix: /loki
  storage:
    filesystem:
      chunks_directory: /loki/chunks
      rules_directory: /loki/rules
  replication_factor: 1
  ring:
    kvstore:
      store: inmemory
schema_config:
  configs:
    - from: "2024-01-01"
      store: tsdb
      object_store: filesystem
      schema: v13
      index:
        prefix: index_
        period: 24h
compactor:
  working_directory: /loki/compactor
  retention_enabled: true
  delete_request_store: filesystem
limits_config:
  allow_structured_metadata: false
  reject_old_samples: false
  retention_period: 72h`
}

func lokiDeployment(name, namespace string, labels map[string]string) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       namespace,
			Labels:          labels,
			OwnerReferences: []metav1.OwnerReference{}, // deleted explicitly (not workload-bound)
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: int32Ptr(1),
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "loki",
						Image: LokiImage,
						Args:  []string{"-config.file=/etc/loki/loki.yaml"},
						Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: LokiPort}},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "config", MountPath: "/etc/loki"},
							{Name: "data", MountPath: "/loki"},
						},
						ReadinessProbe: &corev1.Probe{
							ProbeHandler:        corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/ready", Port: intstr.FromInt32(LokiPort)}},
							InitialDelaySeconds: 10, PeriodSeconds: 5, FailureThreshold: 24,
						},
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: res("50m"), corev1.ResourceMemory: res("192Mi")},
							Limits:   corev1.ResourceList{corev1.ResourceCPU: res("500m"), corev1.ResourceMemory: res("768Mi")},
						},
					}},
					Volumes: []corev1.Volume{
						{Name: "config", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: name}}}},
						{Name: "data", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
					},
				},
			},
		},
	}
}

func lokiService(name, namespace string, labels map[string]string) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels},
		Spec: corev1.ServiceSpec{
			Selector: labels,
			Ports:    []corev1.ServicePort{{Name: "http", Port: LokiPort, TargetPort: intstr.FromInt32(LokiPort)}},
		},
	}
}

// BuildLoki generates the SHARED multitenant Loki (platform namespace):
// ConfigMap + Deployment + Service. Applied idempotently on every
// diagnostics deploy; NEVER deleted by user undeploys (shared
// infrastructure — an admin removes it manually if abandoned).
func BuildLoki(namespace string) []metav1.Object {
	labels := sharedLokiLabels()
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: SharedLokiName, Namespace: namespace, Labels: labels},
		Data:       map[string]string{"loki.yaml": lokiConfig()},
	}
	return []metav1.Object{cm, lokiDeployment(SharedLokiName, namespace, labels), lokiService(SharedLokiName, namespace, labels)}
}

// BuildLokiForUser generates the PER-USER Loki (foreign-cluster BYO
// kubeconfigs and local dev, where no shared store is reachable).
// lokiLabels: the user's labels PLUS a component discriminator — the
// Grafana pod shares the base label set (its labels = user labels +
// admin-ui), so a bare-labels selector would round-robin the Loki
// service and deployment across BOTH pods. The Grafana side keeps its
// own selector (Deployment selectors are immutable — new labels go on
// the Loki side only).
func lokiLabels(user string) map[string]string {
	l := Labels(user)
	l["periscope.example.com/component"] = "loki"
	return l
}

func BuildLokiForUser(namespace, user string) []metav1.Object {
	labels := lokiLabels(user)
	name := LokiName(user)
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels},
		Data:       map[string]string{"loki.yaml": lokiConfig()},
	}
	return []metav1.Object{cm, lokiDeployment(name, namespace, labels), lokiService(name, namespace, labels)}
}

// LokiServiceURL is the in-cluster datasource URL for the store.
func LokiServiceURL(lokiNamespace, lokiName string) string {
	return fmt.Sprintf("http://%s.%s.svc:%d", lokiName, lokiNamespace, LokiPort)
}

// datasourceYAML provisions the per-user Grafana's Loki datasource with
// the user's tenant header: every query the embedded Grafana issues is
// scoped to their tenant at the STORE, not in the UI. The tenant value
// is a server-side secret — the browser never sees it. NOTE: both
// jsonData and secureJsonData live INSIDE the datasource item — at top
// level Grafana ignores them (and silently drops the header value).
func datasourceYAML(lokiURL, tenantID string) string {
	return `apiVersion: 1
datasources:
- name: loki
  type: loki
  access: proxy
  url: ` + lokiURL + `
  isDefault: true
  jsonData:
    httpHeaderName1: 'X-Scope-OrgID'
  secureJsonData:
    httpHeaderValue1: '` + tenantID + `'
`
}

// BuildGrafana generates the per-user Grafana (Deployment + Service +
// ConfigMaps with provisioned tenant-scoped datasource + dashboard).
// lokiURL points at whichever store serves this user (shared platform
// Loki or their own per-user one). namespaces is the user's access list
// — baked into the dashboard as a custom variable whose "All" matches
// exactly those namespaces (see namespaceVariable).
func BuildGrafana(namespace, user, lokiURL, tenantID string, namespaces []string) []metav1.Object {
	labels := Labels(user)
	// the Grafana objects additionally carry the admin-ui companion label
	// so the generic label-based companion finder can locate the service;
	// the per-user NAME is what disambiguates users sharing a namespace.
	grafanaLabels := map[string]string{}
	for k, v := range labels {
		grafanaLabels[k] = v
	}
	grafanaLabels[providers.LabelCompanion] = "admin-ui"
	grafanaName := GrafanaName(user)

	// The ConfigMap data lives in its own variable so the same map feeds
	// the ConfigMap AND the pod-template checksum: any change to the
	// provisioned config (tenant id, loki URL, namespace list) flows into
	// the annotation and rolls the pod (see the podTemplate comment).
	grafanaData := map[string]string{
		"datasources.yaml": datasourceYAML(lokiURL, tenantID),
		"provider.yaml":    "apiVersion: 1\nproviders:\n- name: periscope-diagnostics\n  type: file\n  options:\n    path: /etc/grafana/provisioning/dashboards\n    foldersFromFilesStructure: false\n",
		"diagnostics.json": dashboardJSON(namespaces),
	}
	grafanaCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: grafanaName, Namespace: namespace, Labels: grafanaLabels},
		Data:       grafanaData,
	}

	grafanaDep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:            grafanaName,
			Namespace:       namespace,
			Labels:          grafanaLabels,
			OwnerReferences: []metav1.OwnerReference{},
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: int32Ptr(1),
			Selector: &metav1.LabelSelector{MatchLabels: grafanaLabels},
			Template: corev1.PodTemplateSpec{
				// Checksum of the ConfigMap data: a config change (redeploy
				// after tenant/namespace drift) alters this annotation, so
				// the Deployment rolls the pod and Grafana reprovisions its
				// datasource — instead of silently serving a stale config
				// forever (Kubernetes does NOT restart pods when a ConfigMap
				// changes).
				ObjectMeta: metav1.ObjectMeta{
					Labels:      grafanaLabels,
					Annotations: map[string]string{"periscope.io/grafana-config-hash": configHash(grafanaData)},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "grafana",
						Image: GrafanaImage,
						Env: []corev1.EnvVar{
							// Sub-path serving: requests arrive WITH the
							// proxied prefix (proxy forwards full path).
							{Name: "GF_SERVER_SERVE_FROM_SUB_PATH", Value: "true"},
							{Name: "GF_SERVER_ROOT_URL", Value: "%(protocol)s://%(domain)s%(http_port)s/plugins/" + ProviderType + "/" + namespace},
							// The shell proxy is the auth boundary — no
							// Grafana login inside the iframe.
							{Name: "GF_AUTH_ANONYMOUS_ENABLED", Value: "true"},
							{Name: "GF_AUTH_ANONYMOUS_ORG_ROLE", Value: "Admin"},
							{Name: "GF_AUTH_BASIC_ENABLED", Value: "false"},
							// telemetry off — tool must not phone home
							{Name: "GF_ANALYTICS_REPORTING_ENABLED", Value: "false"},
							{Name: "GF_ANALYTICS_CHECK_FOR_UPDATES", Value: "false"},
							// the provisioned dashboard IS the landing view
							{Name: "GF_DASHBOARDS_DEFAULT_HOME_DASHBOARD_PATH", Value: "/etc/grafana/provisioning/dashboards/diagnostics.json"},
						},
						Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: GrafanaPort}},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "datasources", MountPath: "/etc/grafana/provisioning/datasources"},
							{Name: "dashboards", MountPath: "/etc/grafana/provisioning/dashboards"},
						},
						ReadinessProbe: &corev1.Probe{
							ProbeHandler:        corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/api/health", Port: intstr.FromInt32(GrafanaPort)}},
							InitialDelaySeconds: 5, PeriodSeconds: 5, FailureThreshold: 12,
						},
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: res("50m"), corev1.ResourceMemory: res("192Mi")},
							Limits:   corev1.ResourceList{corev1.ResourceCPU: res("500m"), corev1.ResourceMemory: res("512Mi")},
						},
					}},
					Volumes: []corev1.Volume{
						{Name: "datasources", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: grafanaName}}}},
						{Name: "dashboards", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: grafanaName}, Items: []corev1.KeyToPath{
							{Key: "provider.yaml", Path: "provider.yaml"},
							{Key: "diagnostics.json", Path: "diagnostics.json"},
						}}}},
					},
				},
			},
		},
	}

	grafanaSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: grafanaName, Namespace: namespace, Labels: grafanaLabels},
		Spec: corev1.ServiceSpec{
			Selector: grafanaLabels,
			Ports:    []corev1.ServicePort{{Name: "http", Port: GrafanaPort, TargetPort: intstr.FromInt32(GrafanaPort)}},
		},
	}

	return []metav1.Object{grafanaCM, grafanaDep, grafanaSvc}
}

// dashboardJSON is the provisioned landing dashboard: all container logs
// of the user's namespaces, plus a companion-only panel (Periscope-
// deployed tools carry the provider label → the `companion` stream
// label; everything else in the user's scope ships too — the DATA layer
// stays complete, the VIEW does the scoping). The namespace variable is
// a CUSTOM variable baked from the user's access list (namespaceVariable)
// — the filter cannot drift into namespaces the user may not access.
func dashboardJSON(namespaces []string) string {
	return `{
  "uid": "diagnostics",
  "title": "Diagnostics",
  "tags": ["periscope"],
  "timezone": "browser",
  "editable": true,
  "refresh": "10s",
  "time": { "from": "now-1h", "to": "now" },
  "templating": { "list": [` + namespaceVariable(namespaces) + `]},
  "panels": [
    {
      "id": 1,
      "type": "logs",
      "title": "All container logs",
      "datasource": "loki",
      "gridPos": { "x": 0, "y": 0, "w": 24, "h": 16 },
      "targets": [ { "refId": "A", "expr": "{namespace=~\"$namespace\"}" } ]
    },
    {
      "id": 2,
      "type": "logs",
      "title": "Periscope-deployed tools",
      "datasource": "loki",
      "gridPos": { "x": 0, "y": 16, "w": 24, "h": 12 },
      "targets": [ { "refId": "A", "expr": "{namespace=~\"$namespace\", companion=~\".+\"}" } ]
    }
  ],
  "schemaVersion": 39,
  "version": 1
}`
}

// namespaceVariable renders the dashboard's namespace template variable
// as a Grafana CUSTOM variable over the user's access list: the dropdown
// offers exactly those namespaces, and "All" compiles to a regex that
// matches ONLY them (no `.*` drift). Needs ≥1 namespace — deploy
// refuses without any.
func namespaceVariable(namespaces []string) string {
	opts := []map[string]any{{"text": "All", "value": "$__all"}}
	for _, ns := range namespaces {
		opts = append(opts, map[string]any{"text": ns, "value": ns})
	}
	optsJSON, _ := json.Marshal(opts)
	allValue := strings.Join(namespaces, "|")
	v := map[string]any{
		"name":       "namespace",
		"label":      "Namespace",
		"type":       "custom",
		"multi":      true,
		"includeAll": true,
		"allValue":   allValue,
		"options":    json.RawMessage(optsJSON),
		"current":    map[string]any{"text": "All", "value": "$__all", "selected": true},
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// configHash builds a deterministic checksum over a ConfigMap's data:
// keys are sorted so the same content always hashes the same way. Used
// as a pod-template annotation so the deployment rolls whenever the
// provisioned config changes (see BuildGrafana).
func configHash(data map[string]string) string {
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s=%s\n", k, data[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func res(s string) resource.Quantity {
	q, _ := resource.ParseQuantity(s)
	return q
}

func int32Ptr(i int32) *int32 { return &i }
