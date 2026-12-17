// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package elasticsearch implements the Elasticsearch companion provider:
// detection of Elasticsearch workloads and generation of a Kibana
// admin-UI companion. NOT in the original spec catalog (§6.3) — added
// after live inspection showed org namespaces running Elasticsearch; the
// Kibana/Kibana relationship mirrors mongo-express/MongoDB.
// Deprecated: this native provider is superseded by the declarative
// manifest (deploy/manifests/*.yaml, see internal/providers/manifests).
// It remains compiled as a FALLBACK for deployments without manifests
// (the server registers it only when no manifest declares its id). New
// tools should be manifest-only; do not extend this file.
package elasticsearch

import (
	"context"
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
	// TargetPort is the well-known Elasticsearch HTTP port (convenience
	// fallback only).
	TargetPort = int32(9200)
	// CompanionPort is Kibana's HTTP port.
	CompanionPort = int32(5601)
	// CompanionImage is pinned per companion doc §41 — never :latest.
	// Version-matched to the ES 8.x line observed in org namespaces.
	CompanionImage = "docker.elastic.co/kibana/kibana:8.6.0"
	// CompanionLabelType is the opt-in discovery label value.
	CompanionLabelType = "companions.example.com/type"
)

// Provider implements providers.Provider for Elasticsearch.
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Type() string { return "elasticsearch" }

// KeepFullPath: Kibana is configured with SERVER_BASEPATH = the full
// proxied prefix, so the proxy must forward the original request path.
func (p *Provider) KeepFullPath() bool { return true }

// Detect matches Elasticsearch workloads: label-first (deterministic),
// then the well-known port/image as convenience.
func (p *Provider) Detect(_ context.Context, snap providers.Snapshot) []providers.Detection {
	var out []providers.Detection
	for _, svc := range snap.Services {
		src := p.matchSource(snap, svc)
		if src == "" {
			continue
		}
		d := providers.Detection{
			Type:            p.Type(),
			Namespace:       snap.Name,
			Service:         svc.Name,
			Port:            esPort(svc),
			Source:          src,
			ServiceSelector: svc.Spec.Selector,
		}
		if kind, name := providers.ResolveWorkload(snap, svc); kind != "" {
			d.WorkloadKind, d.WorkloadName = kind, name
		}
		out = append(out, d)
	}
	return out
}

func (p *Provider) matchSource(snap providers.Snapshot, svc corev1.Service) string {
	kind, name := providers.ResolveWorkload(snap, svc)
	for _, w := range providers.WorkloadsOf(snap) {
		if w.Kind != kind || w.Name != name {
			continue
		}
		if w.HasLabel(CompanionLabelType, "elasticsearch") {
			return "label"
		}
	}
	if esPort(svc) != TargetPort {
		return ""
	}
	for _, w := range providers.WorkloadsOf(snap) {
		if w.Kind == kind && w.Name == name && isElasticsearchImage(w) {
			return "image-port"
		}
	}
	return ""
}

func isElasticsearchImage(w providers.Workload) bool {
	for _, c := range w.Containers {
		if strings.Contains(strings.ToLower(c.Image), "elasticsearch") {
			return true
		}
	}
	return false
}

// Companions: Kibana — the Elasticsearch admin/inspection UI. No
// credentials are configured: the ES instance observed in org namespaces
// has an open REST API (verified live); when auth is enabled, the
// companion requires the user to log in via Kibana's own form (same
// pattern as Adminer).
func (p *Provider) Companions() []providers.Companion {
	return []providers.Companion{{
		ID:          "kibana",
		Name:        "Kibana",
		Description: "Inspection UI for Elasticsearch",
		Kind:        "admin-ui",
	}}
}

// BuildCompanion generates the Kibana companion: Deployment + Service +
// NetworkPolicy, owner-linked to the target workload (companion doc
// §16/§45).
func (p *Provider) BuildCompanion(_ context.Context, d providers.Detection, owner *metav1.OwnerReference, companionID string) ([]metav1.Object, error) {
	if companionID != "kibana" {
		return nil, fmt.Errorf("unknown companion %q for %s", companionID, p.Type())
	}
	if d.Service == "" || d.Port == 0 {
		return nil, fmt.Errorf("detection %s/%s: service and port required", d.Namespace, d.WorkloadName)
	}

	labels := providers.CompanionLabels(p.Type(), d.Service)
	labels[providers.LabelCompanion] = companionID // required: lifecycle/uptake matching (see mongodb provider)
	selector := providers.CompanionSelector(p.Type(), d.Service)
	name := providers.CompanionName(d.Service, companionID)
	// Kibana is base-url aware: serve under the full proxied prefix.
	basePath := "/plugins/" + p.Type() + "/" + d.Namespace

	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       d.Namespace,
			Labels:          labels,
			OwnerReferences: providers.OwnerRefs(owner),
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: int32Ptr(1),
			Selector: &metav1.LabelSelector{MatchLabels: selector},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "kibana",
						Image: CompanionImage,
						Env: []corev1.EnvVar{
							{Name: "ELASTICSEARCH_HOSTS", Value: fmt.Sprintf(`["http://%s:%d"]`, d.Service, d.Port)},
							// Kibana is base-url aware: serve under the full
							// proxied prefix (the proxy forwards full path —
							// providers.PathModeAware on this provider).
							// NOTE: SERVER_PUBLICBASEURL must be a full URL —
							// a path fails config validation; omitted (proxy
							// serves same-origin, which is what we want).
							// rewriteBasePath=true: Kibana strips the basePath
							// from incoming requests itself — our proxy does
							// NOT strip it (verified: without this, basePath
							// requests 302-loop and app routes 404).
							{Name: "SERVER_BASEPATH", Value: basePath},
							{Name: "SERVER_REWRITEBASEPATH", Value: "true"},
							// telemetry off — tool must not phone home
							{Name: "TELEMETRY_OPTIN", Value: "false"},
							{Name: "TELEMETRY_ALLOWED", Value: "false"},
						},
						Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: CompanionPort}},
						// Ready == Kibana's own status API responds (it
						// reports ES connectivity state in the payload).
						ReadinessProbe: &corev1.Probe{
							ProbeHandler: corev1.ProbeHandler{
								HTTPGet: &corev1.HTTPGetAction{
									Path: basePath + "/api/status",
									Port: intstr.FromInt32(CompanionPort),
								},
							},
							InitialDelaySeconds: 10, PeriodSeconds: 5,
							FailureThreshold: 30, // kibana startup is slow
						},
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("200m"),
								corev1.ResourceMemory: resource.MustParse("512Mi"),
							},
							Limits: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("1536Mi"),
							},
						},
					}},
				},
			},
		},
	}

	svc := providers.CompanionService(name, d.Namespace, labels, owner, CompanionPort)
	np := providers.CompanionNetworkPolicy(name, d.Namespace, labels, owner, d.ServiceSelector, d.Port)

	return []metav1.Object{dep, svc, np}, nil
}

// --- helpers -------------------------------------------------------------

func int32Ptr(i int32) *int32 { return &i }

func esPort(svc corev1.Service) int32 {
	for _, p := range svc.Spec.Ports {
		if p.Port == TargetPort {
			return p.Port
		}
	}
	return 0
}
