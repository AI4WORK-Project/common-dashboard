<!--
SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
SPDX-License-Identifier: MIT
-->

# Periscope Manual

## What is Periscope

Periscoped is a  one-stop kubernets projects managing interface. It discovers the
workloads in a Kubernetes namespace, services, deployments, statefulsets,
pods, composing matching sets of embedded inspector tools (Mongo
Express, Adminer, Kibana, Headlamp, Loki/Grafana, etc) in one shell, behind one
authorizing proxy. The user opens one URL, logs in once, and every tool for
every namespace they work with is a click away, avoiding kubeconfig juggling,
port-forwarding and the need for multiple scattered multiple credentials.

It works as a single Go binary alongside a React SPA, deployed to Kubernetes with Helm.
It provides continous discovery, with live workload detection from the configured clusters, 
spawning matching companion tools on demand into the same namespace.
Authentication is OIDC (Keycloak) with server-side sessions.

### Applications

Pericope's unit of work is the Application. An Application is the logical 
grouping of multiple namespaces, generally related to a single project, or unit of work.
An Application may bind namespaces across different cluster, local or remote. 
Periscope allows the creation/deletion and management (such as the adding and removal of workspaces)
of Applications via its UI.

### Goals ###

- **No side-by-side tool sprawl** — every inspector is embedded in one UI, one login.
- **Nothing runs without a click** — tools are spawned on explicit user action, and undeployed just as explicitly.
- **Bring your own access** — users upload their own kubeconfig; cluster RBAC is the visibility gate. Periscope acts as the user and never widens permissions.
- **Declarative tools** — tool types are YAML manifests, hot-reloaded. Adding a tool is adding a manifest, no recompile.
- **Multi-cluster** — all uploaded kubeconfigs are simultaneously active; discovery, map, and diagnostics span every cluster.

## Requirements

- **Kubernetes** 1.29+ (k3d for local dev; any cluster with a Traefik or nginx ingress).
- **Helm 3** for deployment.
- **Ingress controller** (Traefik ships with k3d; enable `ingress.tls` or front with a TLS-terminating edge for production).
- **Storage**: 1Gi for Periscope data (kubeconfigs, sessions), 2Gi for the bundled Keycloak Postgres.
- **Auth**: the chart deploys Keycloak 26 + Postgres; an existing Keycloak can be used instead (`auth.enabled: false`, point `auth.issuer` at it).
- **Access model**: users need a kubeconfig whose identity can read the namespaces they want to inspect (pods/deployments = discovery; admin-UI companions need matching secrets access). Restricted identities declare namespaces explicitly.
- **Registry**: server image is a single Go binary; private registries need an `imagePullSecret`.
- **RBAC (platform namespace)**: the server's ServiceAccount needs full CRUD on deployments, services, secrets, statefulsets, pods and networkpolicies **in its own namespace** — it spawns the per-user tools (Headlamp, Grafana/Loki, VictoriaMetrics) there. If the chart does not create the ServiceAccount (pre-existing SA via `serviceAccount.name`), apply this Role + RoleBinding once:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: periscope-tools
  namespace: periscope
rules:
  - apiGroups: ["apps"]
    resources: ["deployments", "statefulsets"]
    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
  - apiGroups: [""]
    resources: ["services", "secrets", "pods"]
    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
  - apiGroups: ["networking.k8s.io"]
    resources: ["networkpolicies"]
    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: periscope-tools
  namespace: periscope
subjects:
  - kind: ServiceAccount
    name: periscope
    namespace: periscope
roleRef:
  kind: Role
  name: periscope-tools
  apiGroup: rbac.authorization.k8s.io
```

Without it every tool spawn fails with `Forbidden` (the SA cannot manage the resources in its own namespace).

## Deploy

### 1. Build and push the image

```bash
docker buildx build --platform linux/amd64 \
  -t <registry>/<project>/periscope:<tag> -t <registry>/<project>/periscope:latest --push .
```

### 2. Install with Helm

```bash
helm install periscope deploy/chart/periscope -n periscope --create-namespace \
  --set image.repository=<registry>/<project>/periscope \
  --set image.tag=<tag> \
  --set imagePullSecret=<pull-secret> \
  --set serviceAccount.name=periscope \
  --set auth.issuer=https://keycloak.example.com/realms/periscope \
  --set ingress.host=periscope.example.com \
  --set ingress.externalScheme=https \
  --set keycloak.host=keycloak.example.com \
  --set keycloak.scheme=https
```

Key values:

| Value | Purpose |
|---|---|Ferris Sweep
| `image.repository` / `tag` | server image; CI sets per commit |
| `imagePullSecret` | existing registry secret for private registries |
| `serviceAccount.name` | pre-existing SA (admin-managed RBAC); "" = chart creates one |
| `defaultInClusterIdentity` | fall back to the pod SA for users without a kubeconfig (demo deployments) |
| `auth.issuer` / `clientID` / `clientSecret` | OIDC (Keycloak realm `periscope`, client `shell`) |
| `namespaces[]` | candidate namespaces with `environment` and detection `hints` |
| `toolManifests.<name>` | declarative tool manifests (see the example below) |
| `ingress.host` / `className` / `traefikEntrypoint` | external URL; `externalScheme: https` behind a TLS edge |
| `keycloak.host` / `ingressHost` / `scheme` | bundled Keycloak hostname + external scheme |
| `persistence` | 1Gi data volume (kubeconfigs, sessions) |

### 3. Tool manifests (declarative tools)

Every tool type is a YAML manifest passed at install time (`--set-file toolManifests.<name>.yaml=<file>`). Example — a MongoDB inspector:

```yaml
id: mongodb
name: MongoDB
description: Document database
match:
  labels: {companions.example.com/type: mongodb}   # explicit tool label wins
  image: ["mongo"]                                 # container-image heuristic
  ports: [27017]
credentialsSecretGuess: "{{.Workload}}-credentials" # secret-name template
companions:
  - id: admin-ui
    name: Mongo Express
    kind: admin-ui                # admin-ui | logs | metrics
    image: mongo-express:1.0.2
    port: 8081
    pathMode: base-url            # base-url aware (sub-path routing)
    targetHostEnv: ME_CONFIG_MONGODB_SERVER  # wiring to the workload
    targetPortEnv: ME_CONFIG_MONGODB_PORT
    credentialEnvs:               # secret KEYS only — values never transit Periscope
      - {env: ME_CONFIG_MONGODB_ADMINUSERNAME, key: username}
      - {env: ME_CONFIG_MONGODB_ADMINPASSWORD, key: password}
    env:
      - {name: ME_CONFIG_SITE_BASEURL, value: "{{.BasePath}}/"}
    probePath: /
```

- `match` decides detection: `labels` is authoritative (companion badge `CONFIG`); `image`/`ports` are heuristics (badge `IMAGE-PORT`).
- Namespaces marked `environment: production` refuse `admin-ui` spawns unless explicitly allowed.
- Manifests are hot-reloaded — adding a tool is adding a manifest, no recompile.

### 4. Verify

```bash
kubectl -n periscope rollout status deployment/periscope-periscope
curl https://periscope.example.com/healthz   # → 200
```

The chart creates no users. Create the first one in the Keycloak admin console, as
described in [Deploying Periscope](../../deployment/docs/kubernetes.md#periscope), then
open the URL, log in and upload a kubeconfig.

## UI User Guide

### Login

Open the Periscope URL → redirected to Keycloak → sign in. First login shows
nothing connected yet.

![Login page](images/login.png)

### Upload a kubeconfig

To allow Periscope to discover namespaces and deployments, first you need to provide it
access to the corresponding cluster. To achive this Periscopes uses Kubeconfig files, that
act as your single cluster configuration key.

Top bar → **Upload kubeconfig** (or the connect prompt on any tab). One upload
per cluster; all uploaded clusters are active simultaneous cluster" concept.
The file is stored server-side only.

![Upload kubeconfig](images/upload_config.png)

### Declare namespaces (restricted identities)

If the identity cannot list namespaces cluster-wide, you may declare the ones you work
with: **Apps tab → "+ Add Namespace"** → pick the cluster, then select from the
auto-fetched list or type a name (validated server-side via SSAR). Declarations
are listed in the **Namespaces** panel, grouped by cluster; **Remove** undeclares.
Identities that can enumerate namespaces skip this step.

![Add Namespace](images/add_namespace.png)

### The tabs

**Apps** — your applications. Create an app, bind declared namespaces to it;
per-app Diagnostics scopes logs/metrics to the bound set.

Creating an app: **+ Add Application**.

![Add Application dialog](images/add_app.png)

Empty state:

![No apps created yet](images/no_apps_created.png)

![Application with bound namespaces](images/app_added.png)

**Map** — embedded Headlamp cluster map. The cluster selector offers each
cluster or **All clusters** (one combined graph). The graph is pre-filtered to
your declared namespaces; the filter inside the map stays fully interactive.

![Map view](images/mapview.png)

**Tools** — the discovery catalogue, scoped to your declared namespaces: every
detected workload with matching inspector companions (Mongo Express, Adminer,
Kibana…). Deploy is always an explicit click; status dots.

**Diagnostics** — namespace metrics (CPU/memory/pod cards + sparklines from
your per-user VictoriaMetrics store) and logs (embedded Grafana + per-user
Loki).

![Diagnostics](images/diagnostics.png)

### Unbind / undeploy

- Removing a namespace from an app only unbinds; **Remove** on the declared
  chips undeclares (per cluster).
- **Undeploy** (Diagnostics / Tools) deletes the per-user stack and its
  collected data — confirm dialog first.
- Deleting a cluster (✕ in the cluster panel) removes its kubeconfig,
  declarations, and tools.
