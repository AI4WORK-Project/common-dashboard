// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

import { useEffect, useState } from 'react'
import { AppsPageContent } from './components/AppsPageContent'
import DiagnosticsMetrics from './components/DiagnosticsMetrics'
import {
  addMyNamespace,
  myNamespaces,
  myNamespacesByCluster,
  removeMyNamespace,
  type Detection,
  type NamespaceResult,
  companionUrl,
  deployDiagnostics,
  deployHeadlamp,
  login,
  logout,
  disconnectCluster,
  kubeconfigStatus,
  me,
  namespaces,
  oidcLogin,
  spawn,
  toolsStatus,
  undeploy,
  undeployDiagnostics,
  undeployHeadlamp,
  uploadKubeconfig,
  deleteCluster,
  type KubeconfigStatus,
  type ToolStatus,
  onUnauthorized,
} from './api'

// Four pages, per product direction:
//   apps        — the landing page: application/workload overview
//   map         — cluster map (Headlamp)
//   tools       — the inspection workspace: cluster tools + workload list +
//                 companion deploy/undeploy (the original portfolio)
//   diagnostics — per-user Loki + Grafana: logs from the user's namespaces
type View =
  | { kind: 'loading' }
  | { kind: 'login'; error?: string; oidc: boolean }
  | { kind: 'apps'; user: string }
  | { kind: 'map'; user: string }
  | { kind: 'tools'; user: string }
  // appName: the specific application the user navigated here for
  // ("app oriented" navigation — an app's diagnostics/tools view). It
  // scopes the page's context; undefined = the user-level page.
  | { kind: 'diagnostics'; user: string; appName?: string }
  | { kind: 'companion'; user: string; detection: Detection }
  | { kind: 'headlamp'; user: string; namespace: string }

export default function App() {
  const [view, setView] = useState<View>({ kind: 'loading' })
  const [visited, setVisited] = useState({ apps: false, map: false, tools: false, diagnostics: false })
  // useClusterData must be called unconditionally at top level (React Hooks rules)
  const appsData = useClusterData({ workloads: true, active: visited.apps })

  useEffect(() => {
    // A network-level drop (edge protection bans, outages) leaves fetch()
    // hanging FOREVER — TCP connects, TLS never completes, no error ever
    // fires. Without a deadline the SPA shows an eternal "Loading…" with
    // zero explanation. Race me() against a timer: if the platform hasn't
    // answered in 12s, surface an actionable message instead.
    let settled = false
    const timer = setTimeout(() => {
      if (settled) return
      settled = true
      setView({
        kind: 'login', oidc: true,
        error: 'The platform is not responding — your connection may be blocked (e.g. by the platform\'s protection system) or the service is down. Try again shortly or contact the administrator.',
      })
    }, 12000)
    me()
      .then((user) => {
        if (settled) return
        settled = true
        clearTimeout(timer)
        setView(user ? { kind: 'apps', user: user.username } : { kind: 'login', oidc: true })
      })
      .catch(() => {
        if (settled) return
        settled = true
        clearTimeout(timer)
        // ANY failure in me() (network error, unexpected server response,
        // JSON parse error) must still resolve the loading state — without
        // this the SPA is stuck on the initial "Loading…" view forever.
        setView({ kind: 'login', oidc: true })
      })
    // Server pod restarts wipe the in-memory session store: every page's
    // API calls then 401, and the silent catch(() => {}) in refresh() left
    // keep-alive pages on an eternal "Loading…" (cluster never set). Any
    // 401 from any api call now flips the SPA back to the login view so
    // the user re-authenticates instead of staring at a spinner.
    return () => {
      clearTimeout(timer)
      onUnauthorized(() => setView((v) => (v.kind === 'login' ? v : { kind: 'login', oidc: true })))
    }
  }, [])

  const toApps = (user: string) => { setView({ kind: 'apps', user }); setVisited(v => ({ ...v, apps: true })) }
  const toMap = (user: string) => { setView({ kind: 'map', user }); setVisited(v => ({ ...v, map: true })) }
  const toTools = (user: string) => { setView({ kind: 'tools', user }); setVisited(v => ({ ...v, tools: true })) }
  const toDiagnostics = (user: string) => { setVisited(v => ({ ...v, diagnostics: true })); setView({ kind: 'diagnostics', user }) }
  // app-oriented entry: diagnostics scoped to one application (its bound
  // namespaces). The app name rides on the view so the page — and future
  // per-app pages (tools, map) — know which application is in focus.
  const toAppDiagnostics = (user: string, appName: string) => { setVisited(v => ({ ...v, diagnostics: true })); setView({ kind: 'diagnostics', user, appName }) }

  switch (view.kind) {
    case 'loading':
      return <div className="status">Loading…</div>
    case 'login':
      return <LoginView onDone={() => setView({ kind: 'apps', user: 'demo' })} initialError={view.error} oidc={view.oidc} />
    case 'apps':
      return <TopNav page="apps" user={view.user} onLogout={() => { logout(); setView({ kind: 'login', oidc: true }) }} onApps={() => toApps(view.user)} onMap={() => toMap(view.user)} onTools={() => toTools(view.user)} onDiagnostics={() => toDiagnostics(view.user)} onAppDiagnostics={(appName) => toAppDiagnostics(view.user, appName)} onOpen={(d) => setView({ kind: 'companion', user: view.user, detection: d })} onHeadlamp={(ns) => setView({ kind: 'headlamp', user: view.user, namespace: ns })} appsData={appsData} visited={visited} setVisited={setVisited} />
    case 'map':
      return <TopNav page="map" user={view.user} onLogout={() => { logout(); setView({ kind: 'login', oidc: true }) }} onApps={() => toApps(view.user)} onMap={() => toMap(view.user)} onTools={() => toTools(view.user)} onDiagnostics={() => toDiagnostics(view.user)} onOpen={(d) => setView({ kind: 'companion', user: view.user, detection: d })} onHeadlamp={(ns) => setView({ kind: 'headlamp', user: view.user, namespace: ns })} visited={visited} setVisited={setVisited} />
    case 'tools':
      return <TopNav page="tools" user={view.user} onLogout={() => { logout(); setView({ kind: 'login', oidc: true }) }} onApps={() => toApps(view.user)} onMap={() => toMap(view.user)} onTools={() => toTools(view.user)} onDiagnostics={() => toDiagnostics(view.user)} onOpen={(d) => setView({ kind: 'companion', user: view.user, detection: d })} onHeadlamp={(ns) => setView({ kind: 'headlamp', user: view.user, namespace: ns })} visited={visited} setVisited={setVisited} />
    case 'diagnostics':
      return <TopNav page="diagnostics" user={view.user} onLogout={() => { logout(); setView({ kind: 'login', oidc: true }) }} onApps={() => toApps(view.user)} onMap={() => toMap(view.user)} onTools={() => toTools(view.user)} onDiagnostics={() => toDiagnostics(view.user)} onOpen={(d) => setView({ kind: 'companion', user: view.user, detection: d })} onHeadlamp={(ns) => setView({ kind: 'headlamp', user: view.user, namespace: ns })} visited={visited} setVisited={setVisited} appName={view.appName} />
    case 'companion':
      return (
        <CompanionView
          user={view.user}
          detection={view.detection}
          onBack={() => toTools(view.user)}
        />
      )
    case 'headlamp':
      return <ToolView user={view.user} namespace={view.namespace} tool="headlamp" title="cluster view" onBack={() => toTools(view.user)} />
  }
}

// TopNav: shared chrome for the pages (tabs + cluster chip + logout).
// ALL pages stay MOUNTED while the app is open — the inactive one is only
// display:none. Tab switching is then instant: the Headlamp map iframe
// keeps its loaded SPA + data instead of rebuilding on every switch.
// The body remounts (key bump) only when the cluster connection changes
// from the chip — pages own their data state, remounting re-runs discovery.
function TopNav({ page, user, onLogout, onApps, onMap, onTools, onDiagnostics, onAppDiagnostics, onOpen, onHeadlamp, appsData, visited, setVisited, appName }: { page: 'apps' | 'map' | 'tools' | 'diagnostics'; user: string; onLogout: () => void; onApps: () => void; onMap: () => void; onTools: () => void; onDiagnostics: () => void; onAppDiagnostics?: (appName: string) => void; onOpen: (d: Detection) => void; onHeadlamp: (ns: string) => void; appsData?: any; visited: { apps: boolean; map: boolean; tools: boolean; diagnostics: boolean }; setVisited: (v: { apps: boolean; map: boolean; tools: boolean; diagnostics: boolean } | ((v: { apps: boolean; map: boolean; tools: boolean; diagnostics: boolean }) => { apps: boolean; map: boolean; tools: boolean; diagnostics: boolean })) => void; appName?: string }) {
  const [dataKey, setDataKey] = useState(0)
  useEffect(() => { setVisited((v) => (v[page] ? v : { ...v, [page]: true })) }, [page])
  return (
    <div className="app">
      <header className="topbar">
        <span className="brand">Periscope</span>
        <nav className="pagetabs">
          <button className={page === 'apps' ? 'active' : ''} onClick={onApps}>Apps</button>
          <button className={page === 'map' ? 'active' : ''} onClick={onMap}>Map</button>
          <button className={page === 'tools' ? 'active' : ''} onClick={onTools}>Tools</button>
          <button className={page === 'diagnostics' ? 'active' : ''} onClick={onDiagnostics}>Diagnostics</button>
        </nav>
        <span className="muted">{user}</span>
        <ClusterChip onLogout={onLogout} onChanged={() => setDataKey((k) => k + 1)} />
      </header>
      <div className="pagebody" key={dataKey}>
        <div className="pageholder" style={{ display: page === 'apps' ? 'flex' : 'none' }}>
          <AppsPageContent 
            active={visited.apps} 
            onMap={onMap}
            onAppDiagnostics={onAppDiagnostics}
            appsData={appsData}
          />
        </div>
        <div className="pageholder" style={{ display: page === 'map' ? 'flex' : 'none' }}>
          <MapPage active={visited.map} />
        </div>
        <div className="pageholder" style={{ display: page === 'tools' ? 'flex' : 'none' }}>
          <ToolsPage active={visited.tools} onOpen={onOpen} onHeadlamp={onHeadlamp} onDiagnostics={onDiagnostics} />
        </div>
        <div className="pageholder" style={{ display: page === 'diagnostics' ? 'flex' : 'none' }}>
          <DiagnosticsPage active={visited.diagnostics} appName={appName} onBack={onApps} />
        </div>
      </div>
    </div>
  )
}

// ClusterChip lives inside TopNav but fetches its own kubeconfig state —
// it is the ONLY piece of the map page that needs cluster data when
// the map tool is already running, so it stays self-contained.
// ClusterChip lives inside TopNav but fetches its own kubeconfig state —
// it is the ONLY piece of the map page that needs cluster data when
// the map tool is already running, so it stays self-contained.
function ClusterChip({ onLogout, onChanged }: { onLogout: () => void; onChanged: () => void }) {
  const [cluster, setCluster] = useState<KubeconfigStatus | null>(null)
  const [authed, setAuthed] = useState(true)
// Removed unused upload modal state

  useEffect(() => {
    kubeconfigStatus().then(setCluster).catch(() => setAuthed(false))
  }, [])

  async function refreshCluster() {
    try {
      const st = await kubeconfigStatus()
      setCluster(st)
    } catch { /* ignore */ }
  }

  async function onUpload(file: File) {
    try {
      const clusterName = prompt('Enter a name for this cluster (e.g., "prod", "staging", "dev"):', 'default')
      if (!clusterName) return
      const st = await uploadKubeconfig(file, clusterName)
      setCluster(st)
      onChanged()
      if (st.headlampSpawnError) {
        alert('kubeconfig connected, but the map instance failed to start:\n' + st.headlampSpawnError)
      }
    } catch (err) {
      alert(err instanceof Error ? err.message : String(err))
    }
  }

  async function onDisconnect(clusterName?: string) {
    try {
      await disconnectCluster(clusterName)
    } catch { /* 401 etc — session may be gone; fall through */ }
    await refreshCluster()
    onChanged()
  }

  // three identity states:
  //  - fallback active (server runs as its own SA): shows the SA context AND
  //    an upload button — a personal kubeconfig overrides the fallback
  //  - own kubeconfig uploaded: shows the context + disconnect (back to fallback)
  //  - not authenticated: login prompt
  const fallback = cluster?.connected && (cluster.clusters ?? []).some(c => c.context?.includes('serviceaccount'))
  
  if (!authed) return <span className="muted">session expired — log in again</span>
  return (
    <>
      <span className="cluster-chip">
        {cluster?.connected ? (
          <>
            {fallback
              ? <>platform identity: <strong>{cluster.clusters?.[0]?.context}</strong></>
              : <>own cluster: <strong>{cluster.clusters?.[0]?.context}</strong></>}
            {' '}
            {' '}<label className="upload"><input type="file" accept=".yaml,.yml,.json,.kubeconfig,.conf,.txt" onChange={(e) => e.target.files?.[0] && onUpload(e.target.files[0])} />{fallback ? 'override with kubeconfig' : 'add cluster'}</label>
            {!fallback && <button onClick={() => onDisconnect(cluster?.clusters?.[0]?.name)}>disconnect</button>}
          </>
        ) : (
          <>platform identity · <label className="upload"><input type="file" accept=".yaml,.yml,.json,.kubeconfig,.conf,.txt" onChange={(e) => e.target.files?.[0] && onUpload(e.target.files[0])} />upload kubeconfig</label></>
        )}
      </span>
      <button onClick={onLogout}>Log out</button>
    </>
  )
}

function LoginView({ onDone, initialError, oidc }: { onDone: () => void; initialError?: string; oidc: boolean }) {
  const [username, setUsername] = useState('demo')
  const [password, setPassword] = useState('demo')
  const [error, setError] = useState<string | undefined>(initialError)

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    try {
      await login(username, password)
      onDone()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Login failed')
    }
  }

  if (oidc) {
    // Auth enabled: single button — the server redirects to Keycloak.
    return (
      <form className="login" onSubmit={(e) => { e.preventDefault(); oidcLogin() }}>
        <h1>Periscope</h1>
        <p className="muted">Sign in with your account (Keycloak)</p>
        <button type="submit">Sign in</button>
        {initialError && <p className="error">{initialError}</p>}
      </form>
    )
  }

  return (
    <form className="login" onSubmit={submit}>
      <h1>Periscope</h1>
      <p className="muted">Simple login (MVP scaffolding — Keycloak OIDC comes with real auth)</p>
      <input value={username} onChange={(e) => setUsername(e.target.value)} placeholder="username" />
      <input value={password} onChange={(e) => setPassword(e.target.value)} type="password" placeholder="password" />
      <button type="submit">Log in</button>
      {error && <p className="error">{error}</p>}
    </form>
  )
}

// ToolView: generic iframe host for spawned cluster tools.
function ToolView({ user, namespace, tool, title, onBack }: { user: string; namespace: string; tool: string; title: string; onBack: () => void }) {
  return (
    <div className="companion">
      <header className="topbar">
        <button onClick={onBack}>← Tools</button>
        <span className="crumbs">{namespace} / <strong>{tool}</strong> ({title})</span>
        <span className="muted">{user} · proxied · session-gated</span>
      </header>
      <iframe title={`${tool} tool`} src={`/plugins/${tool}/${namespace}/`} />
    </div>
  )
}

// StatusDot renders the companion lifecycle state: green = running,
// yellow = deploying, red/grey = not deployed. Busy (deploy/undeploy in
// flight) overrides with a pulsing dot.
function StatusDot({ status, pending }: { status: string; pending?: 'deploying' | 'undeploying' }) {
  const [color, title] =
    pending === 'deploying' || status === 'deploying'
      ? ['var(--signal)', pending === 'undeploying' ? 'undeploying…' : 'deploying…']
      : pending === 'undeploying'
        ? ['var(--signal)', 'undeploying…']
        : status === 'running'
          ? ['var(--ok)', 'running']
          : ['var(--err)', 'not running']
  return (
    <span
      title={title}
      style={{
        display: 'inline-block', width: 9, height: 9, borderRadius: '50%',
        background: color, flexShrink: 0,
        boxShadow: pending || status === 'deploying' ? `0 0 6px ${color}` : 'none',
        animation: pending || status === 'deploying' ? 'pulse 1.2s infinite' : 'none',
      }}
    />
  )
}

// useClusterData: the shared discovery/tools state both pages need.
// opts.workloads — also fetch the namespace/workload scan (Tools needs it;
// Overview only on deploy). opts.active — fetch on first activation, so a
// hidden page costs nothing until visited (keep-alive tab model).
function useClusterData(opts?: { workloads?: boolean; active?: boolean }) {
  const { workloads = true, active = true } = opts ?? {}
  const [myNS, setMyNS] = useState<string[]>([])
  // per-cluster grouping of the declared namespaces (Apps tab dividers)
  const [myNSByCluster, setMyNSByCluster] = useState<Record<string, string[]>>({})
  // myNSLoaded: the declared set is KNOWN (first /api/mynamespaces fetch
  // completed). Before that, myNS=[] means "unknown", not "nothing
  // declared" — consumers that scope views by myNS (the map's ?namespace=
  // pre-filter) must NOT act on the unknown state: the map iframe used to
  // mount without the param during that window and boot with an EMPTY
  // filter = every namespace drawn (the 'added a namespace and the map
  // shows everything' report).
  const [myNSLoaded, setMyNSLoaded] = useState(false)
  const [myNSEntry, setMyNSEntry] = useState('')
  const [myNSBusy, setMyNSBusy] = useState(false)

  const refreshMyNS = () => {
    myNamespaces().then((list) => { setMyNS(list); setMyNSLoaded(true) }).catch(() => {})
    myNamespacesByCluster().then(setMyNSByCluster).catch(() => {})
  }
  useEffect(refreshMyNS, [])

  async function addNamespace() {
    const ns = myNSEntry.trim()
    if (!ns || myNSBusy) return
    setMyNSBusy(true)
    try {
      const r = await addMyNamespace(ns)
      setMyNS(r.namespaces)
      const rej = Object.entries(r.rejected ?? {})
      if (rej.length) {
        setMessages((m) => ({ ...m, ['myns']: `⛔ ${ns}: ${rej[0][1]}` }))
      } else {
        setMessages((m) => { const { ['myns']: _drop, ...rest } = m; return rest })
      }
      setMyNSEntry('')
      refresh()
    } catch (err) {
      setMessages((m) => ({ ...m, ['myns']: '⛔ ' + (err instanceof Error ? err.message : String(err)) }))
    } finally { setMyNSBusy(false) }
  }

  async function removeNamespace(ns: string) {
    try {
      const list = await removeMyNamespace(ns)
      setMyNS(list)
      refresh()
    } catch (err) {
      setMessages((m) => ({ ...m, ['myns']: '⛔ ' + (err instanceof Error ? err.message : String(err)) }))
    }
  }
  const [results, setResults] = useState<NamespaceResult[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState<string | null>(null)
  const [messages, setMessages] = useState<Record<string, string>>({})
  const [cluster, setCluster] = useState<KubeconfigStatus | null>(null)
  const [tools, setTools] = useState<Record<string, ToolStatus>>({})
  const [pending, setPending] = useState<Record<string, 'deploying' | 'undeploying'>>({})
  const [mapDeploying, setMapDeploying] = useState(false)

  // pollCompanion polls discovery until the companion reaches the expected
  // lifecycle state — deployment is asynchronous and SLOW for some tools
  // (Kibana's first start: minutes). The window must cover the slowest
  // companion (10 min at 2s intervals); expiry keeps the spinner (with a
  // visible note) instead of silently freezing the row — the old 30s
  // window made Kibana look 'stuck deploying' until a manual refresh.
  async function pollCompanion(key: string, expect: '' | 'running', d: Detection, companion: string) {
    for (let i = 0; i < 300; i++) {
      await new Promise((res) => setTimeout(res, 2000))
      try {
        const results = await namespaces()
        setResults(results)
        const ns = results.find((n) => n.name === d.namespace)
        const det = ns?.detections.find((x) => x.type === d.type && x.service === d.service)
        const comp = det?.companions.find((c) => c.id === companion)
        if (comp && (expect === 'running' ? comp.status === 'running' : comp.status === '')) {
          break
        }
      } catch { /* keep polling */ }
    }
    setPending((p) => { const { [key]: _drop, ...rest } = p; return rest })
    refresh()
  }

  // mapPoll: while the cluster view is being deployed (fresh deploy from
  // the map page), poll toolsStatus so the map appears the moment the pod
  // is Ready — the map is the map page's headline panel.
  useEffect(() => {
    if (!mapDeploying) return
    const t = setInterval(async () => {
      try {
        const ts = await toolsStatus()
        setTools(ts)
        if (ts.headlamp?.running) setMapDeploying(false)
      } catch { /* keep polling */ }
    }, 2000)
    return () => clearInterval(t)
  }, [mapDeploying])

  const refresh = () => {
    kubeconfigStatus().then(setCluster).catch(() => {})
    toolsStatus().then(setTools).catch(() => {})
    // workload discovery is the SLOW call (RBAC probes per namespace) —
    // only fetch it where the workload list is actually displayed
    if (workloads) namespaces().then(setResults).catch((e) => setError(e instanceof Error ? e.message : String(e)))
  }
  useEffect(() => { if (active) refresh() }, [active])

  // Access self-heal pickup: when the verdict is negative, the server may
  // correct it (degraded probes re-probe in the background) — but nothing
  // else re-fetches kubeconfigStatus on an open page (the keep-alive
  // model fetches on first activation only). Poll briefly; stop the
  // moment the verdict flips or the budget runs out.
  const accessNegative = cluster?.connected && cluster.clusters?.[0]?.access?.canListWorkloads === false
  useEffect(() => {
    if (!accessNegative) return
    let n = 0
    const t = setInterval(async () => {
      n++
      try {
        const c = await kubeconfigStatus()
        if (c.clusters?.[0]?.access?.canListWorkloads) {
          setCluster(c)
          return
        }
      } catch { /* server hiccup — keep polling */ }
      if (n >= 10) clearInterval(t)
    }, 3000)
    return () => clearInterval(t)
  }, [accessNegative])

  async function onUpload(file: File) {
    try {
      const st = await uploadKubeconfig(file)
      setCluster(st)
      refresh()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  async function onDisconnect() {
    try {
      await disconnectCluster()
      setCluster({ connected: false })
      refresh()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  return { results, error, busy, messages, cluster, tools, setTools, pending, setPending, mapDeploying, setMapDeploying, refresh, onUpload, onDisconnect, pollCompanion, setBusy, setMessages, myNS, myNSLoaded, myNSByCluster, myNSEntry, setMyNSEntry, myNSBusy, addNamespace, removeNamespace, refreshMyNS, onDeleteCluster: (clusterName: string) => deleteCluster(clusterName) }
}

// Map page: ONLY the Headlamp map -------------------------------------

// headlampChromeCss hides Headlamp's app chrome (header w/ logo + sidebar)
// inside the same-origin iframe — the map page shows ONLY the data
// region; the embedded tool is not branded.
const headlampChromeCss = `
  .MuiAppBar-root { display: none !important; }
  .MuiDrawer-root { display: none !important; }
  /* the main region indents for the hidden sidebar — reset it */
  main { margin-left: 0 !important; padding-left: 0 !important; }
  /* map-library attribution watermark — no third-party branding either */
  .react-flow__attribution { display: none !important; }
`

function MapPage({ active }: { active: boolean }) {
  const d = useClusterData({ workloads: false, active })
  const { error, cluster, tools, mapDeploying, setMapDeploying, refresh, refreshMyNS, myNSLoaded, myNS, myNSEntry, setMyNSEntry, myNSBusy, addNamespace, messages, onUpload } = d
  // keep-alive staleness guard (same as DiagnosticsPage): declarations made
  // on OTHER pages never reach this instance's myNS snapshot — re-fetch every
  // time the tab becomes active, so the map's ?namespace= pre-filter carries
  // freshly added/removed namespaces.
  useEffect(() => { if (active) refreshMyNS() }, [active])
  // selected map context: the headlamp instance now mounts a MERGED
  // kubeconfig (every uploaded cluster), so the map can render any of
  // the user's clusters — a selector picks which one the iframe shows
  // (namespaces declared on cluster B were invisible while the iframe
  // was hardcoded to the first cluster's context).
  const [mapContext, setMapContext] = useState('')
  const clusterContexts: { name: string; context: string }[] = (cluster?.clusters ?? []).map((c: any) => ({ name: c.name, context: c.context }))
  // Headlamp's cluster URL param accepts MULTIPLE clusters joined with '+':
  // /c/a+b/map selects both clusters and the map's sources fetch resources
  // from every one of them — one combined map view (v0.45 multi-cluster).
  const allContexts = clusterContexts.map((c) => c.context).join('+')
  const defaultMapContext = clusterContexts.length > 1 ? allContexts : (cluster?.clusters?.[0]?.context || 'main')
  const activeContext = mapContext || defaultMapContext
  // encode each segment: '+' is the multi-cluster separator, not data
  const encodedContext = activeContext.split('+').map(encodeURIComponent).join('+')
  // Scope the drawn graph to the user's DECLARED namespaces via Headlamp's
  // ?namespace= query param (useSyncNamespaceParam feeds it into the map's
  // global filter). Without it the filter starts empty = 'all visible', so
  // an enumerating identity (e.g. cluster-admin on mosaic) gets EVERY
  // namespace drawn — including ones that were never declared.
  const nsParam = myNS.length > 0 ? `?namespace=${encodeURIComponent(myNS.join(' '))}` : ''

  // Seed Headlamp's cluster settings (same-origin iframe → shared
  // localStorage): use all accessible namespaces so Headlamp's built-in
  // namespace selector can filter the full list.
  useEffect(() => {
    if (!cluster?.connected) return
    const scope = cluster.clusters?.[0]?.namespaceScope
    const clusterName = cluster.clusters?.[0]?.context || 'main'
    try {
      const key = `cluster_settings.${clusterName}`
      const raw = localStorage.getItem(key)
      const existing = raw ? JSON.parse(raw) : {}
      let dirty = false
      if (scope?.length) {
        const allowed: string[] = existing.allowedNamespaces ?? []
        if (JSON.stringify(allowed) !== JSON.stringify(scope)) {
          existing.allowedNamespaces = scope
          dirty = true
        }
      }
      // Headlamp's prometheus plugin (v0.45): its config lives under the
      // localStorage key 'pluginConfigs' (the plugin-lib's config store,
      // NOT cluster_settings) keyed by plugin name 'prometheus'.
      // isMetricsEnabled gates the pod-page graphs; with autoDetect OFF
      // it uses the explicit address — our per-user metrics store, read
      // through the user's own services/proxy rights.
      if (cluster.clusters?.[0]?.metricsAddress) {
        try {
          const pcKey = 'pluginConfigs'
          const pcRaw = localStorage.getItem(pcKey)
          const pc = pcRaw ? JSON.parse(pcRaw) : {}
          // the plugin's config is PER-CLUSTER: q[clusterName].isMetricsEnabled
          const cfgNext = { isMetricsEnabled: true, autoDetect: false, address: cluster.clusters?.[0]?.metricsAddress }
          // the plugin may be registered under either name — seed both
          for (const plugin of ['prometheus', 'headlamp-prometheus']) {
            pc[plugin] = { ...(pc[plugin] ?? {}), [clusterName]: cfgNext }
          }
          localStorage.setItem(pcKey, JSON.stringify(pc))
        } catch { /* ignore */ }
      }
      if (dirty) localStorage.setItem(key, JSON.stringify(existing))
    } catch { /* private mode etc. — the map just shows its default */ }
  }, [cluster])

  // NOTE: no gate on the namespace scan — the map does not need discovery;
  // the iframe renders the moment toolsStatus reports headlamp running,
  // which is the difference between a slow and a fast first load.
  if (error) return <div className="status">Error: {error}</div>
  if (!cluster) return <div className="status">Loading…</div>

  // Fresh user: no UPLOADED kubeconfig → the upload prompt IS the
  // Overview (the platform-identity fallback powers the Tools page, but
  // the Overview map/declaration flow is personal). The chip's override
  // button remains for later replacements.
  const usingFallback = cluster.source === 'fallback'
  if (usingFallback) {
    return (
      <div className="panel connect-prompt" style={{ maxWidth: 640, margin: '2rem auto' }}>
        <h2>Connect your cluster</h2>
        <label className="upload upload-big">
          <input
            type="file"
            accept=".yaml,.yml,.json,.kubeconfig,.conf,.txt"
            onChange={(e) => e.target.files?.[0] && onUpload(e.target.files[0])}
          />
          Upload kubeconfig
        </label>
      </div>
    )
  }
  // not connected / cannot inspect → the connect prompt IS the page
  // Fresh user, nothing connected yet → the kubeconfig upload prompt IS
  // the Overview. Only after the upload do the next stages appear
  // (declaration menu for restricted identities, map for wide ones).
  // The chip's override button remains for later replacements.
  if (!cluster?.connected) {
    return (
      <div className="panel connect-prompt" style={{ maxWidth: 640, margin: '2rem auto' }}>
        <h2>Connect your cluster</h2>
        <label className="upload upload-big">
          <input
            type="file"
            accept=".yaml,.yml,.json,.kubeconfig,.conf,.txt"
            onChange={(e) => e.target.files?.[0] && onUpload(e.target.files[0])}
          />
          Upload kubeconfig
        </label>
      </div>
    )
  }
  // restricted identity with NO declared namespaces yet → the declaration
  // menu IS the Overview (the map has nothing to draw); it disappears in
  // favor of the map once at least one namespace validates. The gate is
  // ONLY on namespace-list access: an identity whose workload rights live
  // in its own namespaces (canListWorkloads=false — nothing discoverable
  // cluster-scope or in the candidate list) must reach this panel too;
  // declaring namespaces is exactly how such identities unlock the map.
  if (cluster?.connected && !cluster.clusters?.[0]?.access?.canListNamespaces && myNS.length === 0) {
    return (
      <div className="panel connect-prompt" style={{ maxWidth: 640 }}>
        <h2>Namespaces</h2>
        <p className="muted">
          Your kubeconfig cannot list the cluster's namespaces, so the platform can't
          discover them by itself. Declare the ones you work with below — each is
          validated against the cluster (read access to pods or deployments) before
          it is accepted, and the map draws exactly the validated set.
        </p>
        <div className="myns-add">
          <input
            value={myNSEntry}
            onChange={(e) => setMyNSEntry(e.target.value)}
            onKeyDown={(e) => { if (e.key === 'Enter') addNamespace() }}
            placeholder="namespace-name"
          />
          <button disabled={myNSBusy || !myNSEntry.trim()} onClick={addNamespace}>
            {myNSBusy ? '⏳ Validating…' : 'Add namespace'}
          </button>
          {messages['myns'] && <span className="note">{messages['myns']}</span>}
        </div>
      </div>
    )
  }
  // Dead-end only when there is genuinely nothing to draw: not connected,
  // or a restricted identity that never declared a namespace (one with
  // workload rights only in its own namespaces proceeds — the map runs
  // with the user's identity and the declared set scopes what it draws).
  if (!cluster?.connected || (!cluster.clusters?.[0]?.access?.canListWorkloads && myNS.length === 0)) {
    return (
      <div className="panel connect-prompt" style={{ maxWidth: 640 }}>
        {!cluster?.connected ? (
          <>
            <h2>Connect your cluster</h2>
            <p className="muted">
              Upload a kubeconfig (top bar) — discovery, spawning and inspectors all run as your identity, gated by your own cluster RBAC. The kubeconfig is stored server-side only.
            </p>
          </>
        ) : (
          <>
            <h2>⚠ Connected, but this identity can't inspect anything</h2>
            <p className="muted">
              {cluster.clusters?.[0]?.access?.detail ??
                'The identity in your kubeconfig has no workload permissions (list pods/deployments).'}
            </p>
            <p className="muted">
              Declare the namespaces you work with (each is validated against the cluster)
              or ask your cluster admin to grant, in the namespaces you want to inspect:
              <code>get, list, watch, create, patch</code> on <code>deployments, statefulsets, services, secrets, networkpolicies, pods</code>.
            </p>
          </>
        )}
      </div>
    )
  }

  // Main return for map page
  return (
    <div className="overview">
      {!tools.headlamp?.running ? (
        <div className="panel connect-prompt" style={{ maxWidth: 640, margin: '2rem auto' }}>
          <h2>Deploy Cluster Map</h2>
          <p className="muted">
            {mapDeploying ? 'Deploying…' : 'The namespace map needs the cluster view tool — deploying is one explicit click away; nothing runs without your say-so.'}
          </p>
          <button
            disabled={mapDeploying}
            onClick={async () => {
              setMapDeploying(true)
              try {
                await deployHeadlamp('') // server places it in its own namespace
              } catch (err) {
                setMapDeploying(false)
                alert(err instanceof Error ? err.message : String(err))
              }
              refresh()
            }}
          >
            {mapDeploying ? 'Deploying…' : 'Deploy Cluster Map'}
          </button>
        </div>
      ) : !myNSLoaded ? (
        <div className="status">Loading namespaces…</div>
      ) : (
        <>
          {clusterContexts.length > 1 && (
            <div style={{ maxWidth: 1120, margin: '0 auto 0.5rem', display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
              <label className="note">Cluster</label>
              <select
                value={activeContext}
                onChange={(e) => setMapContext(e.target.value)}
                className="input"
                style={{ width: 'auto' }}
              >
                {clusterContexts.length > 1 && (
                  <option value={allContexts}>All clusters ({clusterContexts.length})</option>
                )}
                {clusterContexts.map((c) => (
                  <option key={c.context} value={c.context}>{c.name} ({c.context})</option>
                ))}
              </select>
            </div>
          )}
          <iframe
            title="cluster map"
            className="map-frame"
            // per-user headlamp: clusters are named by the kubeconfig's
            // context; the shared in-cluster instance used "main". With
            // multiple clusters the context is a '+'-joined list (encoded
            // per segment — '+' is the separator, never percent-encoded).
            key={`${activeContext}|${nsParam}`}
            src={`/plugins/headlamp/${tools.headlamp.namespace}/c/${encodedContext}/map${nsParam}`}
            // Same-origin (the proxy serves it) → we may style the iframe
            // document: strip Headlamp's header + sidebar on every load
            // (SPA navigation re-renders content, not the head).
            onLoad={(e) => {
              const doc = e.currentTarget.contentDocument
              if (!doc || doc.getElementById('periscope-chrome')) return
              const s = doc.createElement('style')
              s.id = 'periscope-chrome'
              s.textContent = headlampChromeCss
              doc.head.appendChild(s)
            }}
          />
        </>
      )}
    </div>
  )
}

// --- Diagnostics page: per-user Loki + Grafana over ALL the user's ns ------

function DiagnosticsPage({ active, appName, onBack }: { active: boolean; appName?: string; onBack: () => void }) {
  const d = useClusterData({ workloads: false, active })
  const { error, cluster, tools, setTools, refresh, refreshMyNS, myNS, onUpload } = d
  const [diagDeploying, setDiagDeploying] = useState(false)

  // App context: the application this page is scoped to ("app oriented"
  // navigation — the Apps tab routes here with the app's name). The app's
  // namespace list comes from the SAME localStorage store the Apps tab
  // writes; re-read on re-activation so binding changes there are picked
  // up when the user returns to this tab (keep-alive model: the page
  // stays mounted, so a mount-time snapshot would go stale).
  const [userApps, setUserApps] = useState<any[]>([])
  useEffect(() => {
    if (!active) return
    try {
      const stored = localStorage.getItem('periscope-user-apps')
      setUserApps(stored ? JSON.parse(stored) : [])
    } catch { /* private mode etc. — renders unscoped */ }
  }, [active])
  const app = appName ? userApps.find((a: any) => a.name === appName) : undefined
  const appNamespaces: string[] = app?.namespaces ?? []

  // keep-alive staleness guard: this page's useClusterData instance is
  // separate from the Overview's — declarations made there (or a cluster
  // change) would never propagate to our snapshot of myNS. Re-fetch the
  // declared namespaces every time the tab becomes active.
  useEffect(() => { if (active) refreshMyNS() }, [active])

  // diagPoll: while the stack is being deployed, poll toolsStatus so the
  // dashboard appears the moment Grafana is Ready (same model as the map).
  useEffect(() => {
    if (!diagDeploying) return
    const t = setInterval(async () => {
      try {
        const ts = await toolsStatus()
        setTools(ts)
        if (ts.diagnostics?.running) setDiagDeploying(false)
      } catch { /* keep polling */ }
    }, 2000)
    return () => clearInterval(t)
  }, [diagDeploying])

  if (error) return <div className="status">Error: {error}</div>
  if (!cluster) return <div className="status">Loading…</div>

  // Fresh user: no UPLOADED kubeconfig → the upload prompt IS the page
  // (same grammar as the Overview).
  const usingFallback = cluster.source === 'fallback'
  if (usingFallback || !cluster?.connected) {
    return (
      <div className="panel connect-prompt" style={{ maxWidth: 640, margin: '2rem auto' }}>
        <h2>Connect your cluster</h2>
        <p className="muted">Upload a kubeconfig to see logs from your namespaces.</p>
        <label className="upload upload-big">
          <input
            type="file"
            accept=".yaml,.yml,.json,.kubeconfig,.conf,.txt"
            onChange={(e) => e.target.files?.[0] && onUpload(e.target.files[0])}
          />
          Upload kubeconfig
        </label>
      </div>
    )
  }
  // restricted identity with nothing declared → the logs have no scope
  // yet. Gate ONLY on namespace-list access: identities whose workload
  // rights live in their own namespaces (canListWorkloads=false, no
  // candidate ns hits) reach this prompt too — declaring is their path in.
  if (cluster.clusters?.[0]?.access && !cluster.clusters?.[0]?.access.canListNamespaces && myNS.length === 0) {
    return (
      <div className="panel connect-prompt" style={{ maxWidth: 640, margin: '2rem auto' }}>
        <h2>Declare your namespaces first</h2>
        <p className="muted">
          Your kubeconfig cannot list the cluster's namespaces, so the platform doesn't know
          which namespaces to collect logs from. Declare them on the <strong>Map</strong> tab —
          then the diagnostics stack covers exactly those namespaces.
        </p>
      </div>
    )
  }
  // Declared namespaces are a validated scope even when the identity has
  // no discoverable workload rights anywhere else — the diagnostics
  // shipper runs with the user's identity over exactly the declared set.
  if (!cluster.clusters?.[0]?.access?.canListWorkloads && myNS.length === 0) {
    return (
      <div className="panel connect-prompt" style={{ maxWidth: 640, margin: '2rem auto' }}>
        <h2>⚠ This identity can't inspect anything</h2>
        <p className="muted">
          {cluster.clusters?.[0]?.access?.detail ?? 'The identity in your kubeconfig has no workload permissions (list pods/deployments).'}
        </p>
        <p className="muted">
          Declare the namespaces you work with on the <strong>Map</strong> tab — each is
          validated against the cluster; the diagnostics stack then covers exactly those.
        </p>
      </div>
    )
  }

  if (!tools.diagnostics?.running) {
    return (
      <div className="panel connect-prompt" style={{ maxWidth: 640, margin: '2rem auto' }}>
        <h2>Deploy Diagnostics</h2>
        <p className="muted">
          {diagDeploying
            ? 'Deploying… the dashboard appears automatically when it is ready.'
            : 'The log diagnostics need a Loki + Grafana pair running with your identity — it collects the container logs of ALL your namespaces and lets you explore them here. Deploying is one explicit click away; nothing runs without your say-so.'}
        </p>
        <button
          disabled={diagDeploying}
          onClick={async () => {
            setDiagDeploying(true)
            try {
              await deployDiagnostics()
            } catch (err) {
              setDiagDeploying(false)
              alert(err instanceof Error ? err.message : String(err))
            }
          }}
        >
          {diagDeploying ? 'Deploying…' : 'Deploy Diagnostics'}
        </button>
      </div>
    )
  }

  // App-scoped view: a clear header (which app am I looking at?) + the
  // app's namespaces + their logs and metrics. Without an app the page
  // keeps its user-level scope (all namespaces).
  const appHeader = app ? (
    <div className="panel" style={{ marginBottom: '1rem' }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: '1rem' }}>
        <div>
          <button onClick={onBack} style={{ background: 'none', border: 'none', color: 'var(--muted)', cursor: 'pointer', padding: 0, fontSize: '0.85rem' }}>← All apps</button>
          <h1 style={{ margin: '0.25rem 0 0', fontSize: '1.4rem' }}>{app.name}</h1>
          {app.description && <p className="muted" style={{ margin: '0.25rem 0 0' }}>{app.description}</p>}
        </div>
        <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
          <button onClick={async () => {
            if (!window.confirm('Undeploy the diagnostics stack? Its collected logs are discarded.')) return
            try {
              await undeployDiagnostics()
              refresh()
            } catch (err) {
              alert(err instanceof Error ? err.message : String(err))
            }
          }}>Undeploy</button>
        </div>
      </div>
      <div style={{ marginTop: '0.75rem' }}>
        <div className="muted" style={{ fontSize: '0.8rem', marginBottom: '0.35rem' }}>Namespaces in this app</div>
        {appNamespaces.length === 0 ? (
          <p className="muted" style={{ margin: 0, fontSize: '0.85rem' }}>
            No namespaces bound to this app yet — bind them on the <strong>Apps</strong> tab; logs and metrics here cover the bound set.
          </p>
        ) : (
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.4rem' }}>
            {appNamespaces.map((n) => (
              <span key={n} className="badge ns-ok" style={{ fontFamily: 'monospace' }}>{n}</span>
            ))}
          </div>
        )}
      </div>
    </div>
  ) : appName ? (
    // The app was renamed/removed on the Apps tab while this page stayed
    // mounted — say so instead of showing an unscoped page silently.
    <div className="panel" style={{ marginBottom: '1rem' }}>
      <button onClick={onBack} style={{ background: 'none', border: 'none', color: 'var(--muted)', cursor: 'pointer', padding: 0, fontSize: '0.85rem' }}>← All apps</button>
      <p className="muted" style={{ margin: '0.5rem 0 0' }}>
        Application <strong>{appName}</strong> no longer exists — it may have been renamed or removed on the Apps tab. Showing the unscoped view below.
      </p>
    </div>
  ) : null

  // Logs scope: the provisioned dashboard's `namespace` variable compiles
  // to the USER's whole namespace list; Grafana's var-* query params
  // override it per load, so the iframe shows exactly the app's bound
  // namespaces. Keyed on the app id so switching apps (same mounted page)
  // reliably reloads the iframe even if the param list didn't change.
  const logsSrc = app && appNamespaces.length > 0
    ? `/plugins/diagnostics/${tools.diagnostics.namespace}/?` + appNamespaces.map((n) => `var-namespace=${encodeURIComponent(n)}`).join('&')
    : `/plugins/diagnostics/${tools.diagnostics.namespace}/`

  return (
    <div className="overview">
      {appHeader}
      {!app && (
        <div style={{ display: 'flex', justifyContent: 'flex-end', padding: '0.25rem 0' }}>
          <button onClick={async () => {
            if (!window.confirm('Undeploy the diagnostics stack? Its collected logs are discarded.')) return
            try {
              await undeployDiagnostics()
              refresh()
            } catch (err) {
              alert(err instanceof Error ? err.message : String(err))
            }
          }}>Undeploy</button>
        </div>
      )}
      {/* namespace metrics: the three-phase observability block (summary /
      history / pod health) from the user's own metrics store — coexists
      with the Grafana logs below, the user picks what to focus on. When
      app-scoped, the cards cover exactly the app's bound namespaces. */}
      <DiagnosticsMetrics active={active} namespaces={app ? appNamespaces : undefined} appName={appName} />
      <iframe
        key={app ? app.id : 'all'}
        title={app ? `diagnostics logs — ${app.name}` : 'diagnostics logs'}
        className="map-frame"
        src={logsSrc}
      />
    </div>
  )
}

// --- Tools page: the full inspection workspace -----------------------------

function ToolsPage({ active, onOpen, onHeadlamp, onDiagnostics }: { active: boolean; onOpen: (d: Detection) => void; onHeadlamp: (ns: string) => void; onDiagnostics: () => void }) {
  const d = useClusterData({ workloads: true, active })
  const { results, error, busy, messages, cluster, tools, pending, setPending, refresh, pollCompanion, setBusy, setMessages, myNS, myNSEntry, setMyNSEntry, myNSBusy, addNamespace, removeNamespace } = d

  if (error) return <div className="status">Error: {error}</div>
  if (!results) return <div className="status">Discovering namespaces…</div>

  // Only DECLARED namespaces appear in the catalogue: an identity that can
  // enumerate namespaces (cluster-scope list) would otherwise see every
  // namespace in the cluster as a flat wall of 0/0 rows it cannot inspect.
  // The declaration is the user's explicit scope — the catalogue follows it.
  const declared = new Set(myNS)
  const visible = results.filter((ns) => declared.has(ns.name))

  return (
    <>
      {visible.length === 0 && (
        <div className={`panel ${cluster?.connected ? '' : 'connect-prompt'}`}>
          {!cluster?.connected ? (
            <>
              <h2>Connect your cluster</h2>
              <p className="muted">
                Upload a kubeconfig (top bar) — discovery, spawning and inspectors all run as your identity, gated by your own cluster RBAC. The kubeconfig is stored server-side only.
              </p>
            </>
          ) : !cluster.clusters?.[0]?.access?.canListWorkloads ? (
            <>
              <h2>⚠ Connected, but this identity can't inspect anything</h2>
              <p className="muted">
                {cluster.clusters?.[0]?.access?.detail ??
                  'The identity in your kubeconfig has no workload permissions (list pods/deployments).'}
              </p>
              <p className="muted">
                Ask your cluster admin to grant, in the namespaces you want to inspect:
                <code>get, list, watch, create, patch</code> on <code>deployments, statefulsets, services, secrets, networkpolicies, pods</code>.
              </p>
            </>
          ) : (
            <>
              <h2>No accessible namespaces</h2>
              <p className="muted">
                Connected to <strong>{cluster.clusters?.[0]?.context}</strong> — the identity can list workloads, but no non-system namespace
                is reachable or contains anything. Check the candidate namespace list in the platform config.
              </p>
            </>
          )}
        </div>
      )}
      <div className="panel">
        <h2>Cluster tools</h2>
        <ul>
          <li>
            <StatusDot status={tools.headlamp?.running ? 'running' : ''} />
            <span className="badge src-label">cluster view</span>
            <strong>headlamp</strong> · read-only (built-in <code>view</code> role)
            {tools.headlamp?.running ? (
              <>
                <span className="note">deployed in {tools.headlamp.namespace}</span>
                <button onClick={() => onHeadlamp(tools.headlamp.namespace!)}>Open</button>
                <button onClick={async () => { await undeployHeadlamp(tools.headlamp.namespace!); refresh() }}>Undeploy</button>
              </>
            ) : (
              results.length > 0 && (
                <>
                  <button onClick={async () => {
                    try { await deployHeadlamp(''); refresh() } catch (err) { setMessages((m) => ({ ...m, ['headlamp']: '⛔ ' + (err instanceof Error ? err.message : String(err)) })) }
                  }}>Deploy</button>
                  {messages['headlamp'] && <span className="note">{messages['headlamp']}</span>}
                </>
              )
            )}
          </li>
          <li>
            <StatusDot status={tools.diagnostics?.running ? 'running' : ''} />
            <span className="badge kind-metrics">logs</span>
            <strong>Diagnostics</strong> · container logs for all your namespaces (per-user Grafana over the shared Loki store)
            {tools.diagnostics?.running ? (
              <>
                <span className="note">Grafana in {tools.diagnostics.namespace}</span>
                <button onClick={() => onDiagnostics()}>Open</button>
              </>
            ) : (
              <span className="note">deploy from the Diagnostics page</span>
            )}
          </li>
        </ul>
      </div>
      <div className="panel" id="myns-panel" style={{ margin: '1rem auto' }}>
        <h2>My namespaces</h2>
        <p className="muted">
          Your kubeconfig cannot list the cluster's namespaces — declare the ones you
          work with below. Each is validated against the cluster (read access to pods
          or deployments) before it is accepted; only then does it appear in discovery
          and on the map.
        </p>
        {myNS.length > 0 && (
          <ul className="myns-list">
            {myNS.map((ns) => (
              <li key={ns} className="myns-row">
                <span className="badge ns-ok">validated</span>
                <strong>{ns}</strong>
                <button onClick={async () => removeNamespace(ns)}>Remove</button>
              </li>
            ))}
          </ul>
        )}
        <div className="myns-add">
          <input
            value={myNSEntry}
            onChange={(e) => setMyNSEntry(e.target.value)}
            onKeyDown={(e) => { if (e.key === 'Enter') addNamespace() }}
            placeholder="namespace-name"
          />
          <button disabled={myNSBusy || !myNSEntry.trim()} onClick={addNamespace}>
            {myNSBusy ? '⏳ Validating…' : 'Add namespace'}
          </button>
          {messages['myns'] && <span className="note">{messages['myns']}</span>}
        </div>
      </div>
      {visible.map((ns) => (
        <section key={ns.name} className="panel">
          <h2>
            {ns.name}{' '}
            <span className={`badge env-${ns.environment}`}>{ns.environment}</span>
            {!ns.adminUiAllowed && <span className="badge env-gated">{ns.environment === 'production' ? 'admin UI gated' : 'read-only (viewer)'}</span>}
          </h2>
          {ns.detections.length === 0 && <p className="muted">No known tools detected.</p>}
          <ul>
            {ns.detections.map((d) => {
              const k = `${d.namespace}/${d.type}/${d.service}`
              return (
                <li key={k} className="tool-card">
                  <header className="tool-head">
                    <h3>{d.type}</h3>
                    <span className="tool-target muted">{d.service}:{d.port}{d.workloadName && <> · {d.workloadKind}/{d.workloadName}</>}</span>
                    <span className={`badge src-${d.source}`}>{d.source}</span>
                  </header>
                  <div className="tool-companions">
                  {(d.companions ?? []).length === 0 && <p className="muted companion-empty">No companions available for this tool.</p>}
                  {(d.companions ?? []).map((comp) => {
                      const ck = `${k}/${comp.id}`
                      return (
                        <li key={ck} className="companion-row">
                          <StatusDot status={comp.status} pending={pending[ck]} />
                          <span className="comp-name">{comp.name}</span>
                          <span className="muted comp-desc">{comp.description}</span>
                          <span className={`badge kind-${comp.kind}`}>{comp.kind}</span>
                          {comp.status === 'running' ? (
                            <>
                              {comp.kind === 'admin-ui' && <button onClick={() => onOpen(d)}>Open</button>}
                              <button disabled={busy === ck || pending[ck] !== undefined} onClick={async () => {
                                setBusy(ck)
                                try {
                                  await undeploy(d, comp.id)
                                  setPending((p) => ({ ...p, [ck]: 'undeploying' }))
                                  pollCompanion(ck, '', d, comp.id)
                                } catch (err) { setMessages((m) => ({ ...m, [ck]: '⛔ ' + (err instanceof Error ? err.message : String(err)) })) } finally { setBusy(null) }
                              }}>{pending[ck] === 'undeploying' ? '⏳ Undeploying…' : 'Undeploy'}</button>
                            </>
                          ) : comp.status === 'deploying' ? (
                            <span className="note">⏳ deploying (waiting for pod)…</span>
                          ) : (
                            <button disabled={busy === ck || pending[ck] !== undefined || (comp.kind === 'admin-ui' && !ns.adminUiAllowed)} onClick={async () => {
                              setBusy(ck)
                              try {
                                const r2 = await spawn(d, comp.id)
                                if (r2.policyDenied) {
                                  setMessages((m) => ({ ...m, [ck]: `⛔ ${r2.message}` }))
                                  setBusy(null)
                                  return
                                }
                                setPending((p) => ({ ...p, [ck]: 'deploying' }))
                                pollCompanion(ck, 'running', d, comp.id)
                              } catch (err) {
                                setMessages((m) => ({ ...m, [ck]: '⛔ ' + (err instanceof Error ? err.message : String(err)) }))
                              } finally { setBusy(null) }
                            }}>
                              {busy === ck || pending[ck] === 'deploying' ? '⏳ Deploying…' : 'Deploy'}
                            </button>
                          )}
                          {messages[ck] && <span className="note">{messages[ck]}</span>}
                        </li>
                      )
                    })}
                  </div>
                </li>
              )
            })}
          </ul>
        </section>
      ))}
    </>
  )
}

function CompanionView({ user, detection, onBack }: { user: string; detection: Detection; onBack: () => void }) {
  return (
    <div className="companion">
      <header className="topbar">
        <button onClick={onBack}>← Tools</button>
        <span className="crumbs">
          {detection.namespace} / <strong>{detection.type}</strong> / {detection.service}
        </span>
        <span className="muted">{user} · actions are proxied &amp; logged (MVP: session-checked)</span>
      </header>
      <iframe title={`${detection.type} inspector`} src={companionUrl(detection)} />
    </div>
  )
}
