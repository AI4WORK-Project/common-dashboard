// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

import { useEffect, useMemo, useState } from 'react'
import { metricsHistory, metricsSummary, type MetricsHistory, type MetricsSummary, type NsMetricRow } from '../api'

// DiagnosticsMetrics: the "three phases" observability block that coexists
// with the Grafana logs iframe on the Diagnostics tab.
//
//   Phase 1 — summary: current CPU / memory / pods / restarts per namespace
//             (instant queries against the user's VictoriaMetrics store).
//   Phase 2 — history: sparklines per namespace from range queries.
//   Phase 3 — pod health: ready/total + restart counters on every card.
//
// The store is the shipper's own (runs as the user), so a namespace outside
// the user's scope is never queried or rendered.

const SUMMARY_POLL_MS = 30_000
const HISTORY_POLL_MS = 60_000
const WINDOW = '3h'

export default function DiagnosticsMetrics({ active, namespaces: scope, appName }: { active: boolean; namespaces?: string[]; appName?: string }) {
  // The header names the scope: app-scoped pages show "<app> metrics",
  // the generic (unscoped) page keeps "Namespace metrics".
  const title = appName ? `${appName} metrics` : 'Namespace metrics'
  const [summary, setSummary] = useState<MetricsSummary | null>(null)
  const [history, setHistory] = useState<MetricsHistory | null>(null)
  const [metric, setMetric] = useState<'cpu' | 'memory' | 'pods' | 'restarts'>('cpu')
  const [expanded, setExpanded] = useState<string | null>(null)
  const [err, setErr] = useState('')

  const loadSummary = async () => {
    try {
      const d = await metricsSummary()
      setSummary(d)
      setErr('')
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    }
  }
  const loadHistory = async () => {
    try {
      const d = await metricsHistory(metric, undefined, WINDOW)
      setHistory(d)
    } catch { /* sparklines are best-effort */ }
  }

  useEffect(() => {
    if (!active) return
    loadSummary()
    loadHistory()
    const t1 = setInterval(loadSummary, SUMMARY_POLL_MS)
    const t2 = setInterval(loadHistory, HISTORY_POLL_MS)
    return () => { clearInterval(t1); clearInterval(t2) }
  }, [active, metric])

  // rows: the shipper reports ALL the user's in-scope namespaces; when the
  // page is app-scoped (Diagnostics for one application) only that app's
  // bound namespaces are shown — the store never has data outside the
  // user's scope, so filtering is purely presentational.
  const allRows = summary?.namespaces ?? []
  const rows = scope ? allRows.filter((r) => scope.includes(r.namespace)) : allRows

  if (!summary) {
    return <div className="diag-metrics status">{err ? `Error: ${err}` : 'Loading metrics…'}</div>
  }
  if (!summary.running) {
    return (
      <div className="diag-metrics panel">
        <h2>{title}</h2>
        <p className="muted">
          The metrics shipper isn't running yet — it starts automatically with your connection
          (it collects namespace CPU / memory / pod health). If this message persists after a
          few seconds, re-upload your kubeconfig or declare a namespace on the Map tab.
        </p>
      </div>
    )
  }

  return (
    <div className="diag-metrics panel">
      <div className="diag-metrics-head">
        <h2>{title}</h2>
        <span className="badge ns-ok">last {WINDOW}</span>
      </div>
      <div className="metric-toggles">
        {(['cpu', 'memory', 'pods', 'restarts'] as const).map((m) => (
          <button key={m} className={metric === m ? 'active' : ''} onClick={() => setMetric(m)}>{m}</button>
        ))}
      </div>
      {rows.length === 0 ? (
        <p className="muted">
          {scope
            ? `No metrics yet for the app's namespaces (${scope.join(', ')}) — the shipper samples every 15s.`
            : 'No data in scope yet — the shipper samples every 15s.'}
        </p>
      ) : (
        <ul className="metric-cards">
          {rows.map((r) => (
            <li key={r.namespace} className="metric-card" onClick={() => setExpanded(expanded === r.namespace ? null : r.namespace)}>
              <NsCard row={r} />
              {expanded === r.namespace && (
                <Sparkline data={(history?.series ?? {})[r.namespace] ?? []} metric={metric} />
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

// NsCard: one namespace's current aggregates + pod health (Phase 1 + 3).
function NsCard({ row }: { row: NsMetricRow }) {
  const healthy = row.pods > 0 && row.readyPods === row.pods
  return (
    <div className="ns-card">
      <strong>{row.namespace}</strong>
      <span className="badge ns-ok" style={{ background: healthy ? undefined : 'var(--signal)' }}>{row.readyPods}/{row.pods}</span>
      <span>{Math.round(row.cpuMillicores)}m CPU</span>
      <span>{(row.memoryMiB >= 1024 ? (row.memoryMiB / 1024).toFixed(1) + 'Gi' : Math.round(row.memoryMiB) + 'Mi')}</span>
      {row.restarts > 0 && <span className="badge env-gated">↻{row.restarts}</span>}
    </div>
  )
}

// Formatted per-metric value (axis labels + current-value badge use it).
function fmtMetricValue(metric: string, v: number): string {
  if (metric === 'cpu') return `${v >= 1000 ? Math.round(v) : Math.round(v * 10) / 10}m`
  if (metric === 'memory') return v >= 1024 ? (v / 1024).toFixed(1) + 'Gi' : Math.round(v) + 'Mi'
  return `${Math.round(v)}` // pods / restarts are counts
}

// Sparkline: lightweight SVG line chart — no chart library needed.
// data: [t, v] points (from /api/metrics/history's range query).
//
// The chart carries a real y-axis: the scale is anchored at ZERO (never
// min-fitted, which visually flattens or exaggerates variation) and the
// top/mid/bottom gridline values are rendered as labels next to the
// plot, so the shape can be judged against an absolute scale instead of
// floating aimlessly. The latest value gets a badge with units.
function Sparkline({ data, metric }: { data: [number, number][]; metric: string }) {
  const W = 480, H = 90
  const { path, max, mid, last } = useMemo(() => {
    if (data.length < 2) return { path: '', max: 0, mid: 0, last: 0 }
    const vs = data.map((d) => d[1])
    // Round the max UP so the axis labels read as whole values; a 0
    // anchor keeps magnitudes comparable across namespaces.
    const max = Math.max(...vs)
    const scale = max > 0 ? Math.pow(10, Math.floor(Math.log10(max))) : 1
    const top = Math.ceil(max / scale) * scale || scale
    const pts = data.map((d, i) => {
      const x = (i / (data.length - 1)) * W
      const y = H - (d[1] / top) * H
      return `${i === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`
    }).join(' ')
    return { path: pts, max: top, mid: top / 2, last: vs[vs.length - 1] }
  }, [data])
  const fmt = (v: number) => fmtMetricValue(metric, v)
  return (
    <div className="sparkline">
      <div className="sparkline-axis">
        <span>{fmt(max)}</span>
        <span>{fmt(mid)}</span>
        <span>0</span>
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} width={W} height={H} preserveAspectRatio="none">
        {/* gridlines at 50% and 100% — visually pair with the axis labels */}
        <line x1="0" y1={H / 2} x2={W} y2={H / 2} className="sparkline-grid" />
        <line x1="0" y1={1} x2={W} y2={1} className="sparkline-grid" />
        {path && <path d={path} fill="none" stroke="var(--ok)" strokeWidth="1.5" />}
      </svg>
      <span className="sparkline-now" title={`now: ${fmt(last)}`}>{fmt(last)}</span>
      <span className="muted">{metric} over {WINDOW}</span>
    </div>
  )
}
