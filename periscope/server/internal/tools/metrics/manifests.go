// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package metrics is the platform's self-sustained metrics stack:
// a per-user VictoriaMetrics store (Prometheus-compatible query API +
// remote-write ingestion) and a server-side shipper that samples
// metrics.k8s.io (pod CPU/memory — a permission the calling user
// already has, verified at upload) AS THE USER and remote-writes the
// series into the store. Headlamp's bundled prometheus plugin then
// reads history through the user's own services/proxy rights.
//
// Design constraints (mirroring the log shipper's design):
//   - no node/cluster-level privileges anywhere (no cAdvisor scraping)
//   - one store per USER, covering all their declared/accessible
//     namespaces — matches the per-user headlamp model 1:1
//   - the store lives in a namespace the user can services/proxy into
//     (their first declared namespace; any accessible one otherwise)
//   - data loss is bounded on push failure (retry-once semantics)
package metrics

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/ai4work/periscope/server/internal/providers"
)

const (
	// ProviderType identifies this tool in the platform's tool registry.
	ProviderType = "metrics"

	// Image is pinned per companion doc §41.
	Image = "victoriametrics/victoria-metrics:v1.106.0"

	// Port is the store's HTTP port. NOTE: the headlamp prometheus
	// plugin HARDCODES :9090 in its service-proxy path, and its
	// manual-address mode resolves the service WITHOUT a port — the
	// cleanest fix: make VictoriaMetrics LISTEN on 9090 itself
	// (-httpListenAddr) so every resolution (with/without port) works.
	Port = int32(9090)
	// containerPort is VictoriaMetrics' listen port.
	containerPort = int32(9090)
)

// vmArgs: retention kept short (demo history window); VictoriaMetrics
// accepts Prometheus remote-write ON ITS REGULAR PORT by default
// (-remoteWrite.acceptVMProtocol not needed for /api/v1/write).
func vmArgs() []string {
	return []string{"-retentionPeriod=3d", "-httpListenAddr=:9090"}
}

// Name returns the deterministic per-user store resource name.
func Name(user string) string {
	return providers.CompanionName("periscope", "metrics-"+sanitizeUser(user))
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
	// trim trailing '-' and leading '-'
	for len(out) > 0 && out[len(out)-1] == '-' {
		out = out[:len(out)-1]
	}
	for len(out) > 0 && out[0] == '-' {
		out = out[1:]
	}
	return string(out)
}

// Labels returns the store's label set. The prometheus plugin's
// discovery looks for app.kubernetes.io/name=prometheus (+ component
// labels) cluster-wide; we name the SERVICE "prometheus" instead of
// relying on discovery — the plugin is seeded with the explicit
// address (autoDetect off) — but the labels keep it identifiable.
func Labels(user string) map[string]string {
	l := providers.CompanionLabels(ProviderType, "user-"+sanitizeUser(user))
	l["app.kubernetes.io/name"] = "prometheus"
	l["periscope.example.com/user"] = sanitizeUser(user)
	return l
}

// Build generates the store's resources (Deployment + Service) for the
// given namespace. No NetworkPolicy: like headlamp, the store must be
// reached through the user's services/proxy (CNI-vs-policy quirks made
// headlamp netpol-free — same reasoning; ledger 4e).
func Build(namespace, user string) ([]metav1.Object, error) {
	labels := Labels(user)
	selector := map[string]string{
		providers.LabelProvider:      ProviderType,
		"periscope.example.com/user": labels["periscope.example.com/user"],
	}

	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:            Name(user),
			Namespace:       namespace,
			Labels:          labels,
			OwnerReferences: []metav1.OwnerReference{}, // tool outlives workloads; deleted explicitly
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: int32Ptr(1),
			Selector: &metav1.LabelSelector{MatchLabels: selector},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "victoria-metrics",
						Image: Image,
						Args:  vmArgs(),
						Ports: []corev1.ContainerPort{{ContainerPort: containerPort}},
						ReadinessProbe: &corev1.Probe{
							ProbeHandler: corev1.ProbeHandler{
								HTTPGet: &corev1.HTTPGetAction{Path: "/health", Port: intstr.FromInt32(Port)},
							},
							InitialDelaySeconds: 3,
							PeriodSeconds:       5,
						},
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: cpuReq, corev1.ResourceMemory: memReq},
							Limits:   corev1.ResourceList{corev1.ResourceCPU: cpuLim, corev1.ResourceMemory: memLim},
						},
					}},
				},
			},
		},
	}

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: Name(user), Namespace: namespace, Labels: labels},
		Spec: corev1.ServiceSpec{
			Selector: selector,
			// NO port name: this apiserver's service-proxy with a
			// portless path (services/<name>/proxy — the headlamp
			// plugin's manual-address form) fails when the port is
			// named; unnamed single-port services resolve fine.
			Ports: []corev1.ServicePort{{Port: Port, TargetPort: intstr.FromInt32(containerPort)}},
		},
	}
	return []metav1.Object{dep, svc}, nil
}

var (
	cpuReq = mustQuantity("50m")
	memReq = mustQuantity("128Mi")
	cpuLim = mustQuantity("500m")
	memLim = mustQuantity("512Mi")
)

func mustQuantity(s string) resource.Quantity { return resource.MustParse(s) }

func int32Ptr(i int32) *int32 { return &i }
