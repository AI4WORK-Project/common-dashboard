// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

import { useEffect, useState } from 'react'
import {
  addMyNamespace,
  type ClusterInfo,
  deleteCluster,
  listClusterNamespaces,
} from '../api'

// PodTooltip: the detailed pod list (name + Ready/phase) for one app's
// namespaces, shown only while the app NAME is hovered (React state, not
// CSS :hover — the tooltip must survive being a child of the hover target).
function PodTooltip({ namespaces }: { namespaces: any[] }) {
  const withHealth = namespaces.filter((ns: any) => ns.podHealth?.pods?.length)
  if (withHealth.length === 0) return null
  const running = withHealth.reduce((a: number, ns: any) => a + ns.podHealth.running, 0)
  const total = withHealth.reduce((a: number, ns: any) => a + ns.podHealth.total, 0)
  return (
    <div style={{ position: 'absolute', top: '100%', left: 0, marginTop: '0.4rem', background: 'var(--panel)', border: '1px solid var(--line)', borderRadius: 'var(--radius)', padding: '0.5rem 0.75rem', minWidth: '230px', maxWidth: '340px', maxHeight: '18rem', overflowY: 'auto', boxShadow: '0 4px 12px rgba(0,0,0,0.35)', zIndex: 30, fontSize: '0.7rem', fontFamily: 'monospace', whiteSpace: 'nowrap', textAlign: 'left' }}>
      <div style={{ fontWeight: 'bold', marginBottom: '0.25rem', textAlign: 'center' }}>Pods ({running}/{total})</div>
      {withHealth.map((ns: any) => (
        <div key={ns.name}>
          {withHealth.length > 1 && (
            <div style={{ color: 'var(--muted)', marginTop: '0.25rem' }}>{ns.name} ({ns.podHealth.running}/{ns.podHealth.total})</div>
          )}
          {ns.podHealth.pods.map((pod: any) => (
            <div key={pod.name} style={{ display: 'flex', justifyContent: 'space-between', gap: '0.5rem', padding: '0.1rem 0' }}>
              <span>{pod.name}</span>
              <span style={{ color: pod.ready ? 'var(--ok)' : 'var(--err)' }}>
                {pod.ready ? 'Ready' : pod.phase}
              </span>
            </div>
          ))}
        </div>
      ))}
    </div>
  )
}

// AppsPageContent: user-defined "Applications" grouping namespaces, with
// per-namespace workload detections + pod health.
//
// Restricted identities (kubeconfig without namespace-list access) follow
// the Tools-tab model: the page prompts for explicit namespace declaration
// (each validated against the cluster via SSAR before acceptance) and the
// declared set becomes the namespace universe for discovery — apps are
// then created from that validated set.
export function AppsPageContent(props: any) {
  const { appsData, onMap, onAppDiagnostics } = props

  const d = appsData || {}
  const res: any[] | null = d.results ?? null
  const cl = d.cluster
  const onUpload = d.onUpload
  // Multi-kubeconfig: clusters[] from kubeconfigStatus (updated on every
  // refresh) — ALL clusters are active simultaneously; apps can bind
  // namespaces from any of them.
  const clusters: ClusterInfo[] = cl?.clusters ?? []

  const myNS: string[] = d.myNS ?? []
  // per-cluster grouping of the declared namespaces (server-side, from
  // the userclusters registry) — the list renders one divider group per
  // cluster. Falls back to a single flat group when unavailable.
  const myNSByCluster: Record<string, string[]> = d.myNSByCluster ?? {}
  const removeNamespace = d.removeNamespace ?? (() => {})

  const [userApps, setUserApps] = useState<any[]>([])

  useEffect(() => {
    try {
      const stored = localStorage.getItem('periscope-user-apps')
      const apps = stored ? JSON.parse(stored) : []
      setUserApps(apps.map((app: any) => ({ ...app, namespaces: app.namespaces || [] })))
    } catch {}
  }, [])
  const [showAddModal, setShowAddModal] = useState(false)
  const [newAppName, setNewAppName] = useState('')
  const [newAppDescription, setNewAppDescription] = useState('')
  const [newAppNS, setNewAppNS] = useState<string[]>([])
  // which app's pod tooltip is open (hover on the app name) — hover state,
  // never permanent: the old always-rendered tooltip stacked every
  // namespace's pod list on top of the view.
  const [hoverPods, setHoverPods] = useState<string | null>(null)

  useEffect(() => {
    localStorage.setItem('periscope-user-apps', JSON.stringify(userApps))
  }, [userApps])

  const handleAddApp = (e: React.FormEvent) => {
    e.preventDefault()
    const name = newAppName.trim()
    if (!name) return
    const app = {
      id: crypto.randomUUID(),
      name,
      description: newAppDescription.trim(),
      // bind the already-validated declared namespaces picked in the modal
      namespaces: [...new Set(newAppNS)],
    }
    setUserApps(prev => [...prev, app])
    setNewAppName('')
    setNewAppDescription('')
    setNewAppNS([])
    setShowAddModal(false)
  }

  const [showNsModal, setShowNsModal] = useState<string | null>(null)
  const [newNsName, setNewNsName] = useState('')
  const [nsBusy, setNsBusy] = useState(false)
  const [nsError, setNsError] = useState<string | null>(null)
  // Cluster selection in the Add Namespace modal: which cluster the
  // namespace belongs to determines the SSAR validation target
  const [nsCluster, setNsCluster] = useState<string>('')
  const [nsDropdown, setNsDropdown] = useState<string[] | null>(null)
  const [nsDropdownLoading, setNsDropdownLoading] = useState(false)

  // Auto-fetch namespaces when a cluster with canListNamespaces is selected
  // — no intermediary 'Browse' button needed, the dropdown appears instantly
  useEffect(() => {
    if (!nsCluster) { setNsDropdown(null); return }
    const selected = clusters.find((c: any) => c.name === nsCluster)
    if (!selected?.access?.canListNamespaces) { setNsDropdown(null); return }
    setNsDropdownLoading(true)
    listClusterNamespaces(nsCluster)
      .then((r) => setNsDropdown(r.namespaces))
      .catch(() => setNsDropdown([]))
      .finally(() => setNsDropdownLoading(false))
  }, [nsCluster])

  const openNsModal = (appId: string) => {
    setShowNsModal(appId)
    setNewNsName('')
    setNsError(null)
    setNsCluster(clusters[0]?.name ?? '')
    setNsDropdown(null)
  }

  // handleAddNamespace declares + validates a NEW namespace (server-side
  // SSAR check) and binds it to the app on acceptance.
  const handleAddNamespace = async (appId: string) => {
    const ns = newNsName.trim()
    if (!ns || nsBusy) return
    setNsBusy(true)
    setNsError(null)
    try {
      const r = await addMyNamespace(ns, nsCluster)
      if (r.accepted.length > 0) {
        setUserApps(prev => prev.map((app: any) =>
          app.id === appId ? { ...app, namespaces: [...new Set([...app.namespaces, ...r.accepted])] } : app
        ))
        // refreshMyNS updates the declared namespaces (myNS) in
        // useClusterData — without this, the MapPage's dead-end check
        // (myNS.length === 0) still fires and shows 'no cluster connected'
        // even though namespaces were successfully declared.
        if (typeof d.refreshMyNS === 'function') d.refreshMyNS()
        if (typeof d.refresh === 'function') d.refresh()
      }
      if (Object.keys(r.rejected || {}).length > 0) {
        setNsError(Object.values(r.rejected)[0])
      } else {
        setShowNsModal(null)
      }
    } catch (err) {
      setNsError(err instanceof Error ? err.message : String(err))
    } finally {
      setNsBusy(false)
      setNewNsName('')
    }
  }

  // Unbinding a namespace from an app must NOT undeclare it (other apps
  // may use it; the declaration is the discovery universe). Only the
  // binding is removed; the "Remove" on the declared chips undeclares.
  const handleUnbindNamespace = (appId: string, namespace: string) => {
    setUserApps(prev => prev.map((app: any) =>
      app.id === appId ? { ...app, namespaces: app.namespaces.filter((n: string) => n !== namespace) } : app
    ))
  }

  // bindNamespace: attach an already-validated (declared) namespace to an
  // app — no server call, the SSAR validation happened at declaration.
  const bindNamespace = (appId: string, n: string) => {
    setUserApps(prev => prev.map((app: any) =>
      app.id === appId ? { ...app, namespaces: [...new Set([...app.namespaces, n])] } : app
    ))
  }

  const isLoading = res === null
  if (d.error) return <div className="status">Error: {d.error}</div>
  if (isLoading) return <div className="status">Loading…</div>
  if (!cl) return <div className="status">Loading…</div>

  if (cl.source === 'fallback' || !cl?.connected) {
    return (
      <div className="panel connect-prompt" style={{ maxWidth: 640, margin: '2rem auto' }}>
        <h2>Connect your cluster</h2>
        <p className="muted">Upload a kubeconfig to see your applications and workloads.</p>
        <label className="upload upload-big">
          <input type="file" accept=".yaml,.yml,.json,.kubeconfig,.conf,.txt" onChange={(e) => e.target.files?.[0] && onUpload(e.target.files[0])} />
          Upload kubeconfig
        </label>
      </div>
    )
  }

  const noListAccess = !cl.access?.canListNamespaces

  // Namespace data per app: discovery results for the bound namespaces
  // (restricted identities: discovery covers exactly the declared set).
  const resultsFor = (namespaces: string[]) =>
    res?.filter((ns: any) => namespaces.includes(ns.name)) || []

  const declaredUnbound = (app: any) => myNS.filter((n) => !app.namespaces.includes(n))

  return (
    <div className="apps">
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '1rem' }}>
          <h2 style={{ margin: 0 }}>Applications</h2>
          <button className="add-app-btn" onClick={() => setShowAddModal(true)} style={{ padding: '0.5rem 1rem', background: 'var(--signal)', color: 'var(--ink)', border: 'none', borderRadius: 'var(--radius)', fontWeight: 600, cursor: 'pointer' }}>
            + Add Application
          </button>
        </div>

        {userApps.length === 0 && (
          <p className="muted">
            No applications yet. Create your first application above{noListAccess ? ' — declare namespaces (via "+ Add Namespace") so you can bind them.' : '.'}
          </p>
        )}

        {userApps.map((app: any) => {
          const appNamespaces = resultsFor(app.namespaces)
          const declaredNs = app.namespaces.filter((n: string) => !resultsFor([n]).length)

          return (
            <section key={app.id} className="user-app-section" style={{ marginBottom: '1.5rem', padding: '1rem', background: 'var(--panel2)', border: '1px solid var(--line)', borderRadius: 'var(--radius)' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', marginBottom: '1rem' }}>
                <div>
                  <h3 style={{ margin: '0 0 0.5rem', display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
                    <span
                      style={{ cursor: 'pointer', position: 'relative', display: 'inline-block', textDecoration: hoverPods === app.id ? 'underline dotted' : 'none', textUnderlineOffset: '3px' }}
                      onMouseEnter={() => setHoverPods(app.id)}
                      onMouseLeave={() => setHoverPods(null)}
                      onClick={onMap}
                    >
                      {app.name}
                      {hoverPods === app.id && <PodTooltip namespaces={appNamespaces} />}
                    </span>
                  </h3>
                  {app.description && <p className="muted" style={{ margin: 0 }}>{app.description}</p>}
                </div>
                <div style={{ display: 'flex', gap: '0.5rem', alignItems: 'center' }}>
                  <button onClick={() => setUserApps(prev => prev.filter((a: any) => a.id !== app.id))} style={{ background: 'none', border: '1px solid var(--err)', color: 'var(--err)', padding: '0.25rem 0.5rem', borderRadius: 'var(--radius)', cursor: 'pointer' }} title="Remove application">
                    ✕
                  </button>
                </div>
              </div>

              {app.namespaces.length === 0 && (
                <div style={{ padding: '1rem', background: 'var(--panel)', border: '1px solid var(--line)', borderRadius: 'var(--radius)' }}>
                  <p className="muted" style={{ margin: 0 }}>No namespaces bound yet</p>
                </div>
              )}
              {appNamespaces.map((ns: any) => (
                <section key={ns.name} style={{ marginTop: '1rem', padding: '1rem', background: 'var(--panel)', border: '1px solid var(--line)', borderRadius: 'var(--radius)' }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '0.75rem' }}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
                      {ns.podHealth && (
                        <span style={{ display: 'inline-flex', alignItems: 'center', justifyContent: 'center', width: '2.5rem', height: '1.5rem', background: 'var(--panel2)', border: '1px solid var(--line)', borderRadius: 'var(--radius)', fontSize: '0.7rem', fontFamily: 'monospace', fontWeight: 'bold', color: ns.podHealth.running === ns.podHealth.total && ns.podHealth.total > 0 ? 'var(--ok)' : ns.podHealth.running === 0 ? 'var(--err)' : 'var(--signal)' }}>
                          {ns.podHealth.running}/{ns.podHealth.total}
                        </span>
                      )}
                      <strong style={{ cursor: 'pointer' }} onClick={onMap}>{ns.name}</strong>
                      <span className={"badge env-" + ns.environment}>{ns.environment}</span>
                    </div>
                    <button onClick={() => handleUnbindNamespace(app.id, ns.name)} style={{ background: 'var(--signal)', border: 'none', color: 'var(--ink)', padding: '0.15rem 0.5rem', borderRadius: 'var(--radius)', fontSize: '0.75rem', cursor: 'pointer' }} title="Unbind namespace from app">
                      Remove
                    </button>
                  </div>

                  <ul style={{ listStyle: 'none', padding: 0, margin: 0 }}>
                    {ns.detections.length === 0 && <li className="muted" style={{ padding: '0.25rem 0' }}>No known tools detected.</li>}
                    {ns.detections.map((det: any) => (
                      <li key={ns.name + "/" + det.type + "/" + det.service} style={{ marginBottom: '0.75rem', padding: '0.75rem', background: 'var(--panel2)', border: '1px solid var(--line)', borderRadius: 'var(--radius)' }}>
                        <div style={{ display: 'flex', alignItems: 'center', gap: '0.75rem', marginBottom: '0.5rem', flexWrap: 'wrap' }}>
                          <span style={{ fontWeight: 600, textTransform: 'capitalize' }}>{det.type}</span>
                          <span style={{ color: 'var(--muted)', fontFamily: 'monospace', fontSize: '0.85rem' }}>{det.service}:{det.port}</span>
                          <span className={"badge src-" + det.source}>{det.source}</span>
                          {det.workloadName && <span style={{ color: 'var(--muted)', fontSize: '0.8rem' }}>{det.workloadKind}/{det.workloadName}</span>}
                        </div>
                      </li>
                    ))}
                  </ul>
                </section>
              ))}
              {declaredNs.length > 0 && noListAccess && (
                <div style={{ marginTop: '1rem', padding: '0.75rem', background: 'var(--panel)', border: '1px dashed var(--line)', borderRadius: 'var(--radius)' }}>
                  <p className="muted" style={{ margin: 0, fontSize: '0.85rem' }}>
                    Validated, not yet in discovery: {declaredNs.join(', ')} — discovery is still catching up.
                  </p>
                </div>
              )}
              <div style={{ marginTop: '1rem', paddingTop: '0.75rem', borderTop: '1px solid var(--line)' }}>
                <div style={{ display: 'flex', gap: '0.5rem', alignItems: 'center', marginBottom: '0.5rem' }}>
                  <button onClick={() => openNsModal(app.id)} style={{ padding: '0.25rem 0.5rem', background: 'var(--signal)', color: 'var(--ink)', border: 'none', borderRadius: 'var(--radius)', fontWeight: 600, fontSize: '0.75rem', cursor: 'pointer' }}>
                    + Add Namespace
                  </button>
                  {onAppDiagnostics && (
                    <button onClick={() => onAppDiagnostics(app.name)} style={{ background: 'none', border: '1px solid var(--ok)', color: 'var(--ok)', padding: '0.25rem 0.5rem', borderRadius: 'var(--radius)', cursor: 'pointer' }} title="Diagnostics for this application">
                      Diagnostics
                    </button>
                  )}
                </div>
                {declaredUnbound(app).length > 0 && (
                  <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.35rem' }}>
                    {declaredUnbound(app).map((n: string) => (
                      <button key={n} onClick={() => bindNamespace(app.id, n)} title="Bind to this app" style={{ padding: '0.2rem 0.5rem', background: 'var(--panel)', border: '1px solid var(--line)', borderRadius: 'var(--radius)', fontSize: '0.75rem', cursor: 'pointer' }}>
                        + {n}
                      </button>
                    ))}
                  </div>
                )}
              </div>
            </section>
          )
        })}

      {/* Uploaded clusters — the multi-kubeconfig list: which kubeconfigs the user has added, and which clusters they connect to */}
      <div className="panel" id="apps-clusters-panel" style={{ margin: '2rem auto 1rem', maxWidth: '1200px' }}>
        <h2 style={{ margin: '0 0 0.5rem' }}>Your clusters</h2>
        <p className="muted" style={{ marginTop: 0, marginBottom: '0.75rem' }}>
          Kubeconfigs you've uploaded — each connects to one cluster. Apps can bind namespaces from any of them.
        </p>
        {clusters.length === 0 ? (
          <p className="muted" style={{ margin: 0 }}>
            No clusters yet — upload a kubeconfig in the top bar to add one.
          </p>
        ) : (
          <ul className="myns-list">
            {clusters.map((c) => (
              <li key={c.name} className="myns-row">
                <span className="badge ns-ok">cluster</span>
                <div style={{ flex: 1, minWidth: 0 }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
                    <strong style={{ fontFamily: 'monospace' }}>{c.name}</strong>
                    <span className="badge" style={{ fontSize: '0.65rem' }}>{c.context}</span>
                  </div>
                  <span className="muted" style={{ fontSize: '0.75rem' }}>{c.server}</span>
                </div>
                {c.access && (
                  <span className="muted" style={{ fontSize: '0.75rem', whiteSpace: 'nowrap' }}>
                    {c.access.canListNamespaces ? 'list ns' : 'scoped'} · {c.access.canListWorkloads ? 'workloads' : 'no workload access'}
                  </span>
                )}
                <button
                  onClick={async () => {
                    if (!confirm('Delete cluster "' + c.name + '"? This will remove the kubeconfig and all associated data.')) return
                    try {
                      await deleteCluster(c.name)
                      if (typeof d.refresh === 'function') d.refresh()
                    } catch (err) {
                      alert(err instanceof Error ? err.message : String(err))
                    }
                  }}
                  style={{ background: 'none', border: '1px solid var(--err)', color: 'var(--err)', padding: '0.15rem 0.4rem', borderRadius: 'var(--radius)', fontSize: '0.75rem', cursor: 'pointer' }}
                  title="Delete cluster"
                >
                  ✕
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>

      {/* Namespaces panel — the validated declared set (add via the cluster panel / Add Namespace modal) */}
      {noListAccess && (
        <div className="panel" id="apps-myns-panel" style={{ margin: '2rem auto 1rem', maxWidth: '1200px' }}>
          <h2>Namespaces</h2>
          {myNS.length > 0 && (
            <div className="myns-list">
              {Object.entries(myNSByCluster).length > 0
                ? Object.entries(myNSByCluster).map(([cluster, nss], gi) => (
                    <div key={cluster} className="myns-group" style={gi > 0 ? { marginTop: '1rem', paddingTop: '0.85rem', borderTop: '1px solid var(--line)' } : undefined}>
                      <div style={{ fontSize: '0.72rem', textTransform: 'uppercase', letterSpacing: '0.06em', color: 'var(--muted)', marginBottom: '0.4rem', fontWeight: 600 }}>{cluster}</div>
                      <ul className="myns-list" style={{ margin: 0, padding: 0 }}>
                        {nss.map((ns) => (
                          <li key={ns} className="myns-row">
                            <span className="badge ns-ok">validated</span>
                            <strong>{ns}</strong>
                            <button onClick={async () => removeNamespace(ns)} style={{ background: 'var(--signal)', border: 'none', color: 'var(--ink)', padding: '0.15rem 0.5rem', borderRadius: 'var(--radius)', fontSize: '0.75rem', cursor: 'pointer' }}>Remove</button>
                          </li>
                        ))}
                      </ul>
                    </div>
                  ))
                : (
                  <ul className="myns-list" style={{ margin: 0, padding: 0 }}>
                    {myNS.map((ns) => (
                      <li key={ns} className="myns-row">
                        <span className="badge ns-ok">validated</span>
                        <strong>{ns}</strong>
                        <button onClick={async () => removeNamespace(ns)} style={{ background: 'var(--signal)', border: 'none', color: 'var(--ink)', padding: '0.15rem 0.5rem', borderRadius: 'var(--radius)', fontSize: '0.75rem', cursor: 'pointer' }}>Remove</button>
                      </li>
                    ))}
                  </ul>
                )}
            </div>
          )}
        </div>
      )}

      {showAddModal && (
        <div className="modal-overlay" onClick={() => setShowAddModal(false)} style={{ position: 'fixed', top: 0, left: 0, right: 0, bottom: 0, background: 'rgba(0,0,0,0.5)', display: 'flex', alignItems: 'center', justifyContent: 'center', zIndex: 1000 }}>
          <div className="modal" onClick={e => e.stopPropagation()} style={{ background: 'var(--panel)', padding: '1.5rem', borderRadius: 'var(--radius)', border: '1px solid var(--line)', minWidth: '360px', maxWidth: '90vw' }}>
            <h3 style={{ margin: '0 0 1rem' }}>Add Application</h3>
            <form onSubmit={handleAddApp}>
              <div style={{ marginBottom: '1rem' }}>
                <label style={{ display: 'block', marginBottom: '0.25rem', fontWeight: 500 }}>Name</label>
                <input type="text" value={newAppName} onChange={e => setNewAppName(e.target.value)} placeholder="e.g. Order Service" style={{ width: '100%', padding: '0.5rem', background: 'var(--panel2)', border: '1px solid var(--line)', borderRadius: 'var(--radius)', color: 'var(--text)' }} autoFocus required />
              </div>
              <div style={{ marginBottom: '1rem' }}>
                <label style={{ display: 'block', marginBottom: '0.25rem', fontWeight: 500 }}>Description (optional)</label>
                <textarea value={newAppDescription} onChange={e => setNewAppDescription(e.target.value)} placeholder="Brief description of this application..." rows={3} style={{ width: '100%', padding: '0.5rem', background: 'var(--panel2)', border: '1px solid var(--line)', borderRadius: 'var(--radius)', color: 'var(--text)', resize: 'vertical' }} />
              </div>
              {myNS.length > 0 && (
                <div style={{ marginBottom: '1rem' }}>
                  <label style={{ display: 'block', marginBottom: '0.25rem', fontWeight: 500 }}>Namespaces</label>
                  <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.35rem', padding: '0.5rem', background: 'var(--panel2)', border: '1px solid var(--line)', borderRadius: 'var(--radius)' }}>
                    {myNS.map((n: string) => (
                      <label key={n} style={{ display: 'inline-flex', alignItems: 'center', gap: '0.3rem', fontSize: '0.8rem', cursor: 'pointer', padding: '0.2rem 0.4rem', border: newAppNS.includes(n) ? '1px solid var(--signal)' : '1px solid var(--line)', borderRadius: 'var(--radius)' }}>
                        <input type="checkbox" checked={newAppNS.includes(n)} onChange={() => setNewAppNS(prev => prev.includes(n) ? prev.filter(x => x !== n) : [...prev, n])} />
                        {n}
                      </label>
                    ))}
                  </div>
                </div>
              )}
              <div style={{ display: 'flex', gap: '0.5rem', justifyContent: 'flex-end' }}>
                <button type="button" onClick={() => setShowAddModal(false)} style={{ padding: '0.5rem 1rem', background: 'var(--panel2)', border: '1px solid var(--line)', borderRadius: 'var(--radius)', color: 'var(--text)', cursor: 'pointer' }}>
                  Cancel
                </button>
                <button type="submit" disabled={!newAppName.trim()} style={{ padding: '0.5rem 1rem', background: 'var(--signal)', border: 'none', borderRadius: 'var(--radius)', color: 'var(--ink)', fontWeight: 600, cursor: 'pointer', opacity: newAppName.trim() ? 1 : 0.5 }}>
                  Add Application
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {showNsModal && (() => {
        const app = userApps.find((a: any) => a.id === showNsModal)
        const unbound = app ? declaredUnbound(app) : []
        return (
          <div className="modal-overlay" onClick={() => setShowNsModal(null)} style={{ position: 'fixed', top: 0, left: 0, right: 0, bottom: 0, background: 'rgba(0,0,0,0.5)', display: 'flex', alignItems: 'center', justifyContent: 'center', zIndex: 1000 }}>
            <div className="modal" onClick={e => e.stopPropagation()} style={{ background: 'var(--panel)', padding: '1.5rem', borderRadius: 'var(--radius)', border: '1px solid var(--line)', minWidth: '360px', maxWidth: '90vw' }}>
              <h3 style={{ margin: '0 0 1rem' }}>Add Namespace to Application</h3>
              {unbound.length > 0 && (
                <div style={{ marginBottom: '1rem' }}>
                  <label style={{ display: 'block', marginBottom: '0.25rem', fontWeight: 500 }}>Already validated</label>
                  <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.35rem' }}>
                    {unbound.map((n: string) => (
                      <button key={n} onClick={() => bindNamespace(showNsModal!, n)} style={{ padding: '0.2rem 0.5rem', background: 'var(--panel2)', border: '1px solid var(--line)', borderRadius: 'var(--radius)', fontSize: '0.8rem', cursor: 'pointer' }}>
                        + {n}
                      </button>
                    ))}
                  </div>
                </div>
              )}
              <form onSubmit={(e) => { e.preventDefault(); handleAddNamespace(showNsModal!) }}>
                <div style={{ marginBottom: '1rem' }}>
                  <label style={{ display: 'block', marginBottom: '0.25rem', fontWeight: 500 }}>Cluster</label>
                  <select
                    value={nsCluster}
                    onChange={(e) => {
                      setNsCluster(e.target.value)
                      setNsDropdown(null)
                    }}
                    style={{ width: '100%', padding: '0.5rem', background: 'var(--panel2)', border: '1px solid var(--line)', borderRadius: 'var(--radius)', color: 'var(--text)' }}
                  >
                    {clusters.map((c) => (
                      <option key={c.name} value={c.name}>
                        {c.name} ({c.context})
                      </option>
                    ))}
                  </select>
                </div>
                <div style={{ marginBottom: '1rem' }}>
                  <label style={{ display: 'block', marginBottom: '0.25rem', fontWeight: 500 }}>Namespace</label>
                  <input
                    type="text"
                    list="ns-options"
                    value={newNsName}
                    onChange={e => setNewNsName(e.target.value)}
                    placeholder={nsDropdownLoading ? '⏳ Loading…' : 'Select or type a namespace'}
                    style={{ width: '100%', padding: '0.5rem', background: 'var(--panel2)', border: '1px solid var(--line)', borderRadius: 'var(--radius)', color: 'var(--text)' }}
                    required
                  />
                  <datalist id="ns-options">
                    {nsDropdown?.filter((n) => !app.namespaces.includes(n)).map((n) => (
                      <option key={n} value={n} />
                    ))}
                  </datalist>
                  <p className="muted" style={{ margin: '0.35rem 0 0', fontSize: '0.8rem' }}>
                    {nsDropdown?.length
                      ? 'Pick from the list or type a name — it is validated against the cluster.'
                      : 'Type the namespace name — it will be validated against the cluster.'}
                  </p>
                </div>
                {nsError && <p className="error" style={{ marginBottom: '1rem', fontSize: '0.85rem' }}>{nsError}</p>}
                <div style={{ display: 'flex', gap: '0.5rem', justifyContent: 'flex-end' }}>
                  <button type="button" onClick={() => setShowNsModal(null)} style={{ padding: '0.5rem 1rem', background: 'var(--panel2)', border: '1px solid var(--line)', borderRadius: 'var(--radius)', color: 'var(--text)', cursor: 'pointer' }}>
                    Cancel
                  </button>
                  <button type="submit" disabled={!newNsName.trim() || nsBusy} style={{ padding: '0.5rem 1rem', background: 'var(--signal)', border: 'none', borderRadius: 'var(--radius)', color: 'var(--ink)', fontWeight: 600, cursor: 'pointer', opacity: newNsName.trim() && !nsBusy ? 1 : 0.5 }}>
                    {nsBusy ? '⏳ Validating…' : 'Add Namespace'}
                  </button>
                </div>
              </form>
            </div>
          </div>
        )
      })()}
    </div>
  )
}
