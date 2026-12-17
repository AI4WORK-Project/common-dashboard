// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package mongodb implements the MongoDB companion provider: detection of
// MongoDB workloads and generation of a mongo-express admin-UI companion.
// Deprecated: this native provider is superseded by the declarative
// manifest (deploy/manifests/*.yaml, see internal/providers/manifests).
// It remains compiled as a FALLBACK for deployments without manifests
// (the server registers it only when no manifest declares its id). New
// tools should be manifest-only; do not extend this file.
package mongodb

import (
	"context"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/ai4work/periscope/server/internal/providers"
)

const (
	// TargetPort is the well-known MongoDB port (convenience fallback only).
	TargetPort = int32(27017)
	// CompanionPort is mongo-express's HTTP port.
	CompanionPort = int32(8081)
	// CompanionImage is pinned per companion doc §41 — never :latest.
	CompanionImage = "mongo-express:1.0.2"

	CompanionLabelType = "companions.example.com/type"
)

// Provider implements providers.Provider for MongoDB.
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Type() string { return "mongodb" }

// Companions is the MongoDB companion catalog (companion doc §5). More
// entries (e.g. a metrics exporter) slot in here when the data plane
// lands — the catalog, not the provider core, is the extension point.
func (p *Provider) Companions() []providers.Companion {
	return []providers.Companion{{
		ID:          "admin-ui",
		Name:        "Mongo Express",
		Description: "Administration UI for MongoDB",
		Kind:        "admin-ui",
	}}
}

// KeepFullPath: mongo-express is configured with ME_CONFIG_SITE_BASEURL =
// the full proxied prefix (/plugins/mongodb/{namespace}/), so the proxy
// must forward the original request path — assets like /public/... only
// resolve under that prefix.
func (p *Provider) KeepFullPath() bool { return true }

// BaseURLPrefix is the proxy path prefix this provider's companion lives
// under. mongo-express emits absolute asset URLs from its configured
// baseUrl (ME_CONFIG_SITE_BASEURL), so the companion must know its own
// proxied location — otherwise assets load from `/public/...` at the
// shell origin and the page renders unstyled.
func (p *Provider) BaseURLPrefix() string { return "/plugins/mongodb/" }

// Detect matches MongoDB workloads: first by explicit labels
// (companions.example.com/type — deterministic, companion doc §8), then as
// a convenience by the well-known port/image. Ambiguity stays visible:
// every candidate is returned with its source, nothing guessed silently.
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
			Port:            mongoPort(svc),
			Source:          src,
			ServiceSelector: svc.Spec.Selector,
		}
		if kind, name := providers.ResolveWorkload(snap, svc); kind != "" {
			d.WorkloadKind, d.WorkloadName = kind, name
			if src == "label" {
				d.CredentialsSecret = guessCredentialsSecret(name)
			}
		}
		out = append(out, d)
	}
	return out
}

// matchSource returns "label" or "image-port" for a service, or "".
func (p *Provider) matchSource(snap providers.Snapshot, svc corev1.Service) string {
	kind, name := providers.ResolveWorkload(snap, svc)
	for _, w := range providers.WorkloadsOf(snap) {
		if w.Kind != kind || w.Name != name {
			continue
		}
		if w.HasLabel(CompanionLabelType, "mongodb") {
			return "label"
		}
	}
	if mongoPort(svc) != TargetPort {
		return ""
	}
	for _, w := range providers.WorkloadsOf(snap) {
		if w.Kind == kind && w.Name == name && isMongoImage(w) {
			return "image-port"
		}
	}
	return ""
}

func isMongoImage(w providers.Workload) bool {
	for _, c := range w.Containers {
		img := strings.ToLower(c.Image)
		if strings.Contains(img, "mongo") && !strings.Contains(img, "express") {
			return true
		}
	}
	return false
}

// BuildCompanion generates the mongo-express companion: Deployment +
// Service + NetworkPolicy, owner-linked to the target workload so deleting
// the workload garbage-collects the companion (companion doc §16, §45).
func (p *Provider) BuildCompanion(_ context.Context, d providers.Detection, owner *metav1.OwnerReference, companionID string) ([]metav1.Object, error) {
	if companionID != "admin-ui" {
		return nil, fmt.Errorf("unknown companion %q for %s", companionID, p.Type())
	}
	if d.Service == "" || d.Port == 0 {
		return nil, fmt.Errorf("detection %s/%s: service and port required", d.Namespace, d.WorkloadName)
	}
	// mongo-express reads admin credentials from env at startup, so a
	// secretRef is mandatory here (companion doc §12): values never
	// transit this codebase or the browser.
	if d.CredentialsSecret == "" {
		return nil, fmt.Errorf("detection %s/%s: credentialsSecret required (never embed credentials)", d.Namespace, d.Service)
	}

	labels := providers.CompanionLabels(p.Type(), d.Service)
	labels[providers.LabelCompanion] = companionID
	selector := providers.CompanionSelector(p.Type(), d.Service)
	name := providers.CompanionName(d.Service, "admin-ui")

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
						Name:  "mongo-express",
						Image: CompanionImage,
						Env: []corev1.EnvVar{
							{Name: "ME_CONFIG_MONGODB_SERVER", Value: d.Service},
							{Name: "ME_CONFIG_MONGODB_PORT", Value: fmt.Sprintf("%d", d.Port)},
							{Name: "ME_CONFIG_BASICAUTH", Value: "false"},
							// Tell mongo-express its proxied location so absolute
							// asset URLs (/public/...) resolve through the shell
							// proxy instead of the shell origin (404 → unstyled).
							{Name: "ME_CONFIG_SITE_BASEURL", Value: p.BaseURLPrefix() + d.Namespace + "/"},
							{Name: "ME_CONFIG_MONGODB_ADMINUSERNAME", ValueFrom: providers.SecretRef(d.CredentialsSecret, "username")},
							{Name: "ME_CONFIG_MONGODB_ADMINPASSWORD", ValueFrom: providers.SecretRef(d.CredentialsSecret, "password")},
						},
						Ports: []corev1.ContainerPort{{ContainerPort: CompanionPort}},
						// Ready == the app is actually serving (it binds the
						// port a moment after container start; without this
						// probe "running" was optimistic and requests EOF'd).
						ReadinessProbe: &corev1.Probe{
							// NOTE: probe the configured BASE PATH — with
							// ME_CONFIG_SITE_BASEURL set, "/" is a 404 by
							// design, so the pod would never be Ready.
							ProbeHandler:        corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: p.BaseURLPrefix() + d.Namespace + "/", Port: intstr.FromInt32(CompanionPort)}},
							InitialDelaySeconds: 2, PeriodSeconds: 2,
							FailureThreshold: 15,
						},
						Resources: providers.CompanionResources(), // companion doc §23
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

func mongoPort(svc corev1.Service) int32 {
	for _, p := range svc.Spec.Ports {
		if p.Port == TargetPort {
			return p.Port
		}
	}
	return 0
}

func guessCredentialsSecret(workload string) string {
	return workload + "-credentials"
}
