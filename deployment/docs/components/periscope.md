# Periscope (Kubernetes only)

Periscope finds out what the workloads in a Kubernetes namespace are made of and opens
matching inspection tools (database browsers, log viewers, cluster dashboard…) on
request, all behind one login. Nothing runs until a user asks for it.

It inspects Kubernetes namespaces, so it has nothing to show in a Docker Compose
deployment.

| | |
|---|---|
| Source | `<PERISCOPE_REPO_URL>` (public release pending) |
| Chart | `<PERISCOPE_CHART>` |
| Image | `<PERISCOPE_IMAGE>` |
| Needs | Keycloak (bundled in its chart) and an Ingress for Periscope and Keycloak |

Install it in its own namespace, separate from the AI4Work release: see
[kubernetes.md](../kubernetes.md#periscope).
