// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// API types mirroring the Go server (hand-kept shared schema — Zod comes
// when the API stabilises).

// onUnauthorized: a 401 from ANY api call means the server-side session
// is gone (pod restart wipes the in-memory session store). The SPA must
// re-login — silently swallowing the 401 left pages on an eternal
// "Loading…" (kubeconfigStatus' catch(() => {}) never set the cluster).
export function onUnauthorized(cb: () => void): () => void {
  const h = () => cb()
  window.addEventListener('periscope:unauthorized', h)
  return () => window.removeEventListener('periscope:unauthorized', h)
}
function authFail(): Error {
  window.dispatchEvent(new Event('periscope:unauthorized'))
  return new Error('unauthorized')
}
export interface Companion {
  id: string
  name: string
  description: string
  kind: 'admin-ui' | 'metrics' | string
  status: '' | 'deploying' | 'running'
  running: boolean
}

export interface Detection {
  type: string
  namespace: string
  service: string
  port: number
  credentialsSecret?: string
  workloadKind?: string
  workloadName?: string
  companions: Companion[]
  source: 'config' | 'label' | 'image-port'
}

export interface Pod {
  name: string
  ready: boolean
  phase: string
}

export interface PodHealth {
  running: number
  total: number
  pods?: Pod[]
}

export interface NamespaceResult {
  name: string
  environment: string
  adminUiAllowed: boolean
  detections: Detection[]
  companionUptake: Record<string, { running: boolean }>
  podHealth?: PodHealth
}

export interface SpawnResult {
  detection: Detection
  spawned: boolean
  policyDenied?: boolean
  message: string
}

export async function login(username: string, password: string): Promise<void> {
  const res = await fetch('/api/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username, password }),
  })
  if (!res.ok) throw new Error(res.status === 401 ? 'Invalid credentials' : 'Login failed')
}

export async function logout(): Promise<void> {
  await fetch('/api/logout', { method: 'POST' })
}

export async function me(): Promise<{ username: string; demo: boolean; globalRole: string } | null> {
  const res = await fetch('/api/me')
  if (!res.ok) return null
  return res.json()
}

// OIDC flow: navigate the browser to Keycloak, then back to /api/auth/callback.
export function oidcLogin(): void {
  window.location.href = '/api/auth/login'
}

// --- Bring-your-own-access (uploaded kubeconfig) --------------------------

export interface AccessReport {
  canListNamespaces: boolean
  canListWorkloads: boolean
  detail?: string
}

export interface ClusterInfo {
  name: string
  context: string
  server: string
  access?: AccessReport
  namespaceScope?: string[]
  source: 'uploaded' | 'fallback'
  metricsAddress?: string
}

export interface KubeconfigStatus {
  connected: boolean
  /** All clusters uploaded by the user — ALL are active simultaneously */
  clusters?: ClusterInfo[]
  /** identity origin: the user's uploaded kubeconfig or the platform's
   * in-cluster SA fallback */
  source?: 'uploaded' | 'fallback'
  /** the user's metrics store address ("<ns>/<service>") when running */
  metricsAddress?: string
  /** Error message if headlamp spawn failed */
  headlampSpawnError?: string
}

export async function kubeconfigStatus(): Promise<KubeconfigStatus> {
  const res = await fetch('/api/kubeconfig')
  if (res.status === 401) throw authFail()
  if (!res.ok) throw new Error('status failed: ' + (await res.text()))
  return res.json()
}

export async function uploadKubeconfig(file: File, clusterName?: string): Promise<KubeconfigStatus> {
  const body = new FormData()
  body.append('kubeconfig', file)
  if (clusterName) body.append('clusterName', clusterName)
  const res = await fetch('/api/kubeconfig', { method: 'POST', body })
  if (!res.ok) throw new Error((await res.text()) || 'Upload rejected')
  // After upload, fetch the FULL status (activeCluster + clusters[]) from
  // the server — constructing a partial response locally would miss the
  // clusters[] list, causing the new cluster to flash and disappear from
  // the UI until the next page refresh.
  return kubeconfigStatus()
}

export async function disconnectCluster(clusterName?: string): Promise<void> {
  const url = clusterName ? `/api/kubeconfig?clusterName=${encodeURIComponent(clusterName)}` : '/api/kubeconfig'
  const res = await fetch(url, { method: 'DELETE' })
  if (!res.ok) throw new Error(await res.text())
}

// --- My namespaces (manual declaration for restricted identities) ---------

export async function myNamespaces(clusterName?: string): Promise<string[]> {
  const url = clusterName ? `/api/mynamespaces?clusterName=${encodeURIComponent(clusterName)}` : '/api/mynamespaces'
  const res = await fetch(url)
  if (!res.ok) throw new Error(await res.text())
  const d = await res.json()
  return d.namespaces ?? []
}

// myNamespacesByCluster: the declared namespaces grouped by the cluster
// they belong to — the Apps tab renders one divider group per cluster.
export async function myNamespacesByCluster(): Promise<Record<string, string[]>> {
  const res = await fetch('/api/mynamespaces?groupByCluster=true')
  if (!res.ok) throw new Error(await res.text())
  const d = await res.json()
  return d.byCluster ?? {}
}

export async function addMyNamespace(namespace: string, clusterName?: string): Promise<{ accepted: string[]; rejected: Record<string, string>; namespaces: string[] }> {
  const body = JSON.stringify({ namespace, clusterName })
  const res = await fetch('/api/mynamespaces', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body,
  })
  if (!res.ok) throw new Error(await res.text())
  return res.json()
}

export async function removeMyNamespace(namespace: string, clusterName?: string): Promise<string[]> {
  const params = new URLSearchParams({ namespace })
  if (clusterName) params.append('clusterName', clusterName)
  const res = await fetch(`/api/mynamespaces?${params.toString()}`, { method: 'DELETE' })
  if (!res.ok) throw new Error(await res.text())
  const d = await res.json()
  return d.namespaces ?? []
}

// --- Cluster management (multi-kubeconfig) -------------------------------

/** List discoverable namespaces for a SPECIFIC cluster (by name) — used
 * by the "Add Namespace" modal's dropdown when the cluster's identity
 * can list namespaces cluster-wide. */
export async function listClusterNamespaces(clusterName: string): Promise<{ namespaces: string[]; canListNamespaces: boolean }> {
  const res = await fetch(`/api/clusters/${encodeURIComponent(clusterName)}/namespaces`)
  if (!res.ok) throw new Error(await res.text())
  return res.json()
}

export async function listClusters(): Promise<ClusterInfo[]> {
  const res = await fetch('/api/clusters')
  if (!res.ok) throw new Error(await res.text())
  return res.json()
}

export async function deleteCluster(clusterName: string): Promise<void> {
  const res = await fetch(`/api/clusters/${encodeURIComponent(clusterName)}`, { method: 'DELETE' })
  if (!res.ok) throw new Error(await res.text())
}

// --- Cluster tools (deployed into the user's own cluster) -----------------

export interface ToolStatus {
  running: boolean
  namespace?: string
}

export async function toolsStatus(): Promise<Record<string, ToolStatus>> {
  const res = await fetch('/api/tools')
  if (!res.ok) throw new Error(await res.text())
  return res.json()
}

export async function deployHeadlamp(namespace: string): Promise<ToolStatus> {
  const res = await fetch('/api/tools/headlamp', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ namespace }), // '' → server places it in its own namespace
  })
  if (!res.ok) throw new Error(await res.text())
  return res.json()
}

export async function undeployHeadlamp(namespace: string): Promise<void> {
  const res = await fetch(`/api/tools/headlamp?namespace=${encodeURIComponent(namespace)}`, { method: 'DELETE' })
  if (!res.ok) throw new Error(await res.text())
}

// --- Diagnostics (shared multitenant Loki + per-user Grafana) -------------

export async function deployDiagnostics(): Promise<ToolStatus> {
  const res = await fetch('/api/tools/diagnostics', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({}), // the server places the stack where the user's identity can reach it
  })
  if (!res.ok) throw new Error(await res.text())
  return res.json()
}

export async function undeployDiagnostics(): Promise<void> {
  const res = await fetch('/api/tools/diagnostics', { method: 'DELETE' })
  if (!res.ok) throw new Error(await res.text())
}

// --- Metrics (namespace aggregates from the user's VictoriaMetrics store) --

export interface NsMetricRow {
  namespace: string
  cpuMillicores: number
  memoryMiB: number
  pods: number
  readyPods: number
  restarts: number
}

export interface MetricsSummary {
  running: boolean
  namespaces?: NsMetricRow[]
}

export interface MetricsHistory {
  running: boolean
  series?: Record<string, [number, number][]>
}

export async function metricsSummary(): Promise<MetricsSummary> {
  const res = await fetch('/api/metrics/summary')
  if (res.status === 401) throw authFail()
  if (!res.ok) throw new Error('metrics summary failed: ' + (await res.text()))
  return res.json()
}

export async function metricsHistory(
  metric: 'cpu' | 'memory' | 'pods' | 'restarts',
  namespace?: string,
  window?: string,
): Promise<MetricsHistory> {
  const params = new URLSearchParams({ metric })
  if (namespace) params.set('namespace', namespace)
  if (window) params.set('window', window)
  const res = await fetch('/api/metrics/history?' + params.toString())
  if (res.status === 401) throw authFail()
  if (!res.ok) throw new Error('metrics history failed: ' + (await res.text()))
  return res.json()
}

export async function namespaces(): Promise<NamespaceResult[]> {
  const res = await fetch('/api/namespaces')
  if (res.status === 401) throw authFail()
  if (!res.ok) throw new Error('Discovery failed: ' + (await res.text()))
  return res.json()
}

export async function spawn(d: Detection, companion: string): Promise<SpawnResult> {
  const res = await fetch('/api/companions/spawn', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ namespace: d.namespace, type: d.type, service: d.service, port: d.port, companion }),
  })
  if (!res.ok) throw new Error('Spawn failed: ' + (await res.text()))
  return res.json()
}

export async function undeploy(d: Detection, companion: string): Promise<void> {
  const res = await fetch('/api/companions/undeploy', {
    method: 'DELETE',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ namespace: d.namespace, type: d.type, service: d.service, port: d.port, companion }),
  })
  if (!res.ok) throw new Error(await res.text())
}

// Companion proxy path — the only route to an embedded tool (spec §6.4.1).
export function companionUrl(d: Detection): string {
  return `/plugins/${d.type}/${d.namespace}/`
}
