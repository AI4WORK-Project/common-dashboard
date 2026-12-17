// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package postgres implements the PostgreSQL companion provider:
// detection of Postgres workloads and generation of an Adminer admin-UI
// companion. It is the second provider — added without touching the core
// engine, validating the provider abstraction (companion doc §17).
// Deprecated: this native provider is superseded by the declarative
// manifest (deploy/manifests/*.yaml, see internal/providers/manifests).
// It remains compiled as a FALLBACK for deployments without manifests
// (the server registers it only when no manifest declares its id). New
// tools should be manifest-only; do not extend this file.
package postgres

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
	// TargetPort is the well-known PostgreSQL port (convenience fallback only).
	TargetPort = int32(5432)
	// CompanionPort is Adminer's HTTP port.
	CompanionPort = int32(8080)
	// CompanionImage is pinned per companion doc §41 — never :latest.
	CompanionImage = "adminer:4.8.1"

	CompanionLabelType = "companions.example.com/type"
)

// Provider implements providers.Provider for PostgreSQL.
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Type() string { return "postgres" }

// Companions is the PostgreSQL companion catalog.
func (p *Provider) Companions() []providers.Companion {
	return []providers.Companion{{
		ID:          "admin-ui",
		Name:        "Adminer",
		Description: "Administration UI for SQL databases",
		Kind:        "admin-ui",
	}}
}

// Detect matches PostgreSQL workloads: first by explicit labels
// (companions.example.com/type — deterministic, companion doc §8), then
// as a convenience by the well-known port/image.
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
			Port:            pgPort(svc),
			Source:          src,
			ServiceSelector: svc.Spec.Selector,
		}
		if kind, name := providers.ResolveWorkload(snap, svc); kind != "" {
			d.WorkloadKind, d.WorkloadName = kind, name
			// Unlike mongo-express, Adminer does not read credentials from
			// env at startup — its login form collects them from the user.
			// The secretRef is carried for the future auto-login path.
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
		if w.HasLabel(CompanionLabelType, "postgres") {
			return "label"
		}
	}
	if pgPort(svc) != TargetPort {
		return ""
	}
	for _, w := range providers.WorkloadsOf(snap) {
		if w.Kind == kind && w.Name == name && isPostgresImage(w) {
			return "image-port"
		}
	}
	return ""
}

func isPostgresImage(w providers.Workload) bool {
	for _, c := range w.Containers {
		if strings.Contains(strings.ToLower(c.Image), "postgres") {
			return true
		}
	}
	return false
}

// BuildCompanion generates the Adminer companion: Deployment + Service +
// NetworkPolicy, owner-linked to the target workload. Credentials are NOT
// injected: Adminer's login form collects user/password from the operator
// (they live in the target namespace's Secret, e.g. postgres-credentials).
// ADMINER_DEFAULT_SERVER prefills the connection target so only the
// credentials are typed.
func (p *Provider) BuildCompanion(_ context.Context, d providers.Detection, owner *metav1.OwnerReference, companionID string) ([]metav1.Object, error) {
	if companionID != "admin-ui" {
		return nil, fmt.Errorf("unknown companion %q for %s", companionID, p.Type())
	}
	if d.Service == "" || d.Port == 0 {
		return nil, fmt.Errorf("detection %s/%s: service and port required", d.Namespace, d.WorkloadName)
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
						Name:  "adminer",
						Image: CompanionImage,
						Env: []corev1.EnvVar{
							{Name: "ADMINER_DEFAULT_DRIVER", Value: "pgsql"},
							{Name: "ADMINER_DEFAULT_SERVER", Value: d.Service},
							{Name: "ADMINER_DESIGN", Value: "dracula"},
						},
						Ports: []corev1.ContainerPort{{ContainerPort: CompanionPort}},
						// Ready == actually serving (see mongodb provider note).
						ReadinessProbe: &corev1.Probe{
							ProbeHandler:        corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/", Port: intstr.FromInt32(CompanionPort)}},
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

func pgPort(svc corev1.Service) int32 {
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
