<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Periscope (Kubernetes only)

Periscope finds out what the workloads in a Kubernetes namespace are made of and opens
matching inspection tools (database browsers, log viewers, cluster dashboard…) on
request, all behind one login. Nothing runs until a user asks for it.

It inspects Kubernetes namespaces, so it has nothing to show in a Docker Compose
deployment.

| | |
|---|---|
| Source | [`periscope/`](../../../periscope) in this repository (Go server and React web app) |
| Chart | [`periscope/deploy/chart/periscope`](../../../periscope/deploy/chart/periscope) |
| Image | `ghcr.io/ai4work-project/periscope:<version>`, published from the first kit release after v1.0.0; or build it with `scripts/build-images.sh periscope` |
| Manual | [`periscope/docs/manual.md`](../../../periscope/docs/manual.md) |
| Needs | Keycloak (bundled in its chart) and an Ingress for Periscope and Keycloak |

Install it in its own namespace, separate from the AI4Work release: see
[kubernetes.md](../kubernetes.md#periscope).

## Using Periscope

This section is for the people who look inside a running AI4Work deployment: operators,
developers and support staff. It assumes Periscope is installed and you have a Periscope
account.

### Before you start

You need:

- the Periscope address and an account. The deployer creates accounts in Keycloak;
- a **kubeconfig** file for each cluster you want to inspect. Periscope acts as the
  identity in that file and never sees more than it allows. Ask your cluster admin for
  one that can at least read pods, deployments, statefulsets and services in the
  namespaces you work with (e.g. `ai4work`). To open a database browser, it also needs
  to read that namespace's Secrets.

### 1. Sign in

Open the Periscope address. You are sent to the Keycloak sign-in page; after signing in
you come back to Periscope. On your first visit nothing is connected yet.

### 2. Connect a cluster

Choose **Upload kubeconfig** in the top bar (or in the "Connect your cluster" prompt)
and pick your kubeconfig file. Periscope checks it can reach the cluster and what the
identity may do, then keeps the file on the server only: it is never sent back to the
browser.

Upload one file per cluster. All connected clusters are active at the same time. To
disconnect a cluster, choose ✕ next to it in the cluster panel: this removes its
kubeconfig, its namespaces and any tools started for it.

### 3. Add your namespaces (only if asked)

If your identity may not list all namespaces in the cluster, tell Periscope which ones
you work with: **Apps** tab → **+ Add Namespace** → pick the cluster → choose a namespace
from the list or type its name (for AI4Work, usually `ai4work`). Periscope checks that
you may read it. Added namespaces appear in the **Namespaces** panel, grouped by
cluster; **Remove** takes one away. If your identity can list namespaces, skip this step.

### 4. Group namespaces into an application

An **application** is a named group of namespaces, possibly from several clusters, that
belong to one project. **Apps** tab → **+ Add Application** → give it a name and
description → **+ Add Namespace** to bind namespaces to it. For an AI4Work site,
one application holding the `ai4work` namespace is enough; add more if you run, for
example, a test and a production namespace.

Each namespace in an application lists the services Periscope recognised, how it
recognised them (`CONFIG` = declared by the deployer, `IMAGE-PORT` = guessed from the
container image or port) and the workload behind each. **Remove** on a namespace only
unbinds it from the application.

### 5. The tabs

- **Map**: a live diagram of the workloads, services and pods in your namespaces. Pick
  one cluster or **All clusters**. You can filter inside the map.
- **Tools**: the services Periscope recognised, each with the inspection tools it can
  start for it, such as a database browser. **Deploy** starts a tool in that service's
  namespace; a dot shows its state (yellow = starting, green = running). **Open** shows
  the tool inside Periscope. **Undeploy** stops it. Nothing starts without your click.
- **Diagnostics**: CPU, memory and pod counts per namespace, and the container logs of
  all your namespaces in an embedded Grafana. From an application, **Diagnostics**
  limits this to its namespaces. Logs are kept for 72 hours. **Undeploy** removes your
  diagnostics stack and the data it collected (you are asked to confirm).

### What Periscope shows in an AI4Work deployment

| AI4Work part | Map and Diagnostics | Tools |
|---|---|---|
| Postgres (`ai4work-postgres`, used by the what-if tool) | yes | **Adminer** database browser. Sign in with user and database `ai4work` and the Postgres password from your Helm values |
| Kafka, RabbitMQ | yes | none: Periscope has no tool for them yet |
| SWS, adapter, semantic bus, context awareness, LTA, what-if tool | yes | none: they are applications, not databases. Use their logs in **Diagnostics** |

A tool started from Periscope runs in the `ai4work` namespace next to the service it
inspects. It can only reach that one service, and it is deleted with it.

If the deployer marked a namespace as `environment: production` in Periscope's values,
database browsers cannot be started there. This is on purpose.

### When something is wrong

| What you see | Likely reason |
|---|---|
| Upload of the kubeconfig is refused | The file's cluster address isn't reachable from Periscope, or its credentials have expired. Ask your cluster admin for a new one |
| A namespace is missing | Your identity cannot read it, or (restricted identities) you have not added it in step 3 |
| A service is in the Map but not in **Tools** | Periscope has no tool for that kind of service (see the table above) |
| **Deploy** fails with `Forbidden` | Your identity may not create workloads in that namespace, or Periscope's own service account lacks rights in its namespace. Tell the deployer |
| A database browser asks for credentials | Expected for Adminer: it does not sign in for you |
