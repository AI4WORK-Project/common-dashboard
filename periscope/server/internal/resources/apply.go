// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package resources holds the actuation helpers: server-side apply of
// provider-generated objects (idempotent by construction — spawning twice
// converges, companion doc §6/§31 reconciliation semantics without a
// controller).
package resources

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Applier applies typed objects with server-side apply. Typed objects do
// not carry their GVK (TypeMeta is cleared on decode/encode), so the
// applier resolves it from the scheme before applying — otherwise
// controller-runtime rejects the patch with "invalid object type".
type Applier struct {
	scheme *runtime.Scheme
}

func NewApplier(scheme *runtime.Scheme) *Applier {
	return &Applier{scheme: scheme}
}

// Apply performs a server-side apply with Periscope's field manager.
// ForceOwnership lets Periscope adopt fields in previously unmanaged
// objects.
func (a *Applier) Apply(ctx context.Context, c client.Client, obj client.Object) error {
	gvks, _, err := a.scheme.ObjectKinds(obj)
	if err != nil || len(gvks) == 0 {
		return fmt.Errorf("resolve GVK for %T: %v", obj, err)
	}
	// Set TypeMeta so the apply patch serialises with identity; the
	// embedded object is fresh from the provider, mutation is safe.
	obj.GetObjectKind().SetGroupVersionKind(gvks[0])

	if err := c.Patch(ctx, obj, client.Apply, client.FieldOwner("periscope"), client.ForceOwnership); err != nil {
		return fmt.Errorf("apply %s %s/%s: %w", gvks[0].Kind, obj.GetNamespace(), obj.GetName(), err)
	}
	return nil
}

// ApplyAll applies a set of objects in order (Deployment, Service,
// NetworkPolicy — order is cosmetic; SSA convergence is what matters).
func (a *Applier) ApplyAll(ctx context.Context, c client.Client, objs []runtime.Object) error {
	for _, o := range objs {
		typed, ok := o.(client.Object)
		if !ok {
			return fmt.Errorf("object %T is not a client.Object", o)
		}
		if err := a.Apply(ctx, c, typed); err != nil {
			return err
		}
	}
	return nil
}
