// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package engine wires discovery, gating and actuation together: it is the
// MVP stand-in for the composition engine — HTTP-triggered today,
// operator-shaped (provider registry, SSA, ownerRef GC) so it can grow
// into the CRD-based Companion Operator without a rewrite.
package engine

import (
	"context"
	"fmt"
	"log/slog"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/ai4work/periscope/server/internal/discovery"
	"github.com/ai4work/periscope/server/internal/providers"
	"github.com/ai4work/periscope/server/internal/resources"
)

// Engine spawns companions from detections.
type Engine struct {
	apply    *resources.Applier
	registry *providers.Registry
	cfg      *discovery.Config
	log      *slog.Logger
}

func New(applier *resources.Applier, registry *providers.Registry, cfg *discovery.Config, log *slog.Logger) *Engine {
	return &Engine{apply: applier, registry: registry, cfg: cfg, log: log}
}

// Spawn builds and applies the companion for a detection. It re-checks
// environment gating server-side (the UI gate is not trusted) and logs
// every decision — the precursor of audit events (D19) and policy-denied
// conditions (companion doc §32/§34).
// Spawn deploys ONE companion (user's explicit choice) acting as the
// caller's identity: cl is the user's uploaded-cluster client
// (bring-your-own-access mode).
func (e *Engine) Spawn(ctx context.Context, cl client.Client, d providers.Detection, companionID string) (Result, error) {
	res := Result{Detection: d}

	p, ok := e.registry.Get(d.Type)
	if !ok {
		return res, fmt.Errorf("no provider for type %q", d.Type)
	}
	comp, ok := providers.CompanionByID(p.Companions(), companionID)
	if !ok {
		return res, fmt.Errorf("unknown companion %q for type %q", companionID, d.Type)
	}
	res.Companion = companionID

	entry := e.cfg.Entry(d.Namespace)
	// Environment gate applies per companion KIND: admin UIs are denied
	// by default in production; metrics companions are allowed (companion
	// doc §34/§43).
	if comp.Kind == "admin-ui" && !entry.AdminUIAllowed() {
		e.log.Warn("policy-denied: admin UI companion refused",
			"namespace", d.Namespace, "environment", entry.Environment,
			"provider", d.Type, "target", d.Service, "companion", companionID)
		res.PolicyDenied = true
		res.Message = fmt.Sprintf("admin UI companions are disabled in %s namespaces (explicit allowAdminUi required)", entry.Environment)
		return res, nil
	}

	// Resolve the owner (target workload) so companion lifecycle follows
	// the workload's (companion doc §16, §45).
	snap, err := e.snapshot(ctx, cl, d.Namespace)
	if err != nil {
		return res, fmt.Errorf("snapshot %s: %w", d.Namespace, err)
	}
	owner := providers.OwnerReferenceFor(snap, d.WorkloadKind, d.WorkloadName)
	if owner == nil {
		e.log.Warn("spawning companion without ownerRef (target workload unknown)",
			"namespace", d.Namespace, "detection", discovery.Key(d))
	}

	objs, err := p.BuildCompanion(ctx, d, owner, companionID)
	if err != nil {
		return res, err
	}
	for _, o := range objs {
		typed, ok := o.(runtime.Object)
		if !ok {
			return res, fmt.Errorf("provider %s produced non-runtime resource %T", d.Type, o)
		}
		if err := e.apply.ApplyAll(ctx, cl, []runtime.Object{typed}); err != nil {
			return res, err
		}
	}

	res.Spawned = true
	res.Message = fmt.Sprintf("companion %s applied (%d resources)", objName(objs), len(objs))
	e.log.Info("companion spawned", "namespace", d.Namespace, "provider", d.Type,
		"target", d.Service, "resources", len(objs), "ownerRef", owner != nil)
	return res, nil
}

// Result is the spawn API response.
type Result struct {
	Detection    providers.Detection `json:"detection"`
	Companion    string              `json:"companion"`
	Spawned      bool                `json:"spawned"`
	PolicyDenied bool                `json:"policyDenied,omitempty"`
	Message      string              `json:"message"`
}

// Undeploy removes ONE companion (by its labels) — the user's explicit
// choice; companions for RBAC-forbidden namespaces fail with the cluster's
// error.
func (e *Engine) Undeploy(ctx context.Context, cl client.Client, d providers.Detection, companionID string) error {
	p, ok := e.registry.Get(d.Type)
	if !ok {
		return fmt.Errorf("no provider for type %q", d.Type)
	}
	if _, ok := providers.CompanionByID(p.Companions(), companionID); !ok {
		return fmt.Errorf("unknown companion %q for type %q", companionID, d.Type)
	}
	selector := map[string]string{
		providers.LabelManagedBy: "periscope",
		providers.LabelProvider:  d.Type,
		providers.LabelTarget:    d.Service,
		providers.LabelCompanion: companionID,
	}
	for _, proto := range []client.Object{
		&appsv1.Deployment{},
		&corev1.Service{},
		&networkingv1.NetworkPolicy{},
	} {
		if err := cl.DeleteAllOf(ctx, proto, client.InNamespace(d.Namespace), client.MatchingLabels(selector)); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("undeploy %s/%s/%s: %w", d.Namespace, d.Type, companionID, err)
		}
	}
	e.log.Info("companion undeployed", "namespace", d.Namespace, "provider", d.Type,
		"target", d.Service, "companion", companionID)
	return nil
}

// snapshot rebuilds the namespace snapshot for owner resolution. It
// duplicates discovery.Service.snapshot on purpose: the engine only needs
// it at spawn time; when this grows into the Companion Operator, this
// becomes the controller's informer-backed view.
func (e *Engine) snapshot(ctx context.Context, cl client.Client, namespace string) (providers.Snapshot, error) {
	snap := providers.Snapshot{Name: namespace, Environment: e.cfg.Entry(namespace).Environment}

	var dep appsv1.DeploymentList
	if err := cl.List(ctx, &dep, client.InNamespace(namespace)); err != nil {
		return snap, err
	}
	for i := range dep.Items {
		snap.Deployments = append(snap.Deployments, &dep.Items[i])
	}
	var ss appsv1.StatefulSetList
	if err := cl.List(ctx, &ss, client.InNamespace(namespace)); err != nil {
		return snap, err
	}
	for i := range ss.Items {
		snap.StatefulSets = append(snap.StatefulSets, &ss.Items[i])
	}
	var svcs corev1.ServiceList
	if err := cl.List(ctx, &svcs, client.InNamespace(namespace)); err != nil {
		return snap, err
	}
	snap.Services = svcs.Items
	return snap, nil
}

func objName(objs []metav1.Object) string {
	if len(objs) == 0 {
		return ""
	}
	return objs[0].GetName()
}
