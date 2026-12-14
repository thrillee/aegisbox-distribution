'use client'

import { useState, useEffect, useCallback } from 'react'
import { Loader2, BarChart3 } from 'lucide-react'
import { ReloadButton } from '@/components/dashboard/reload-button'

interface RouteStat {
  connectionId: number | null
  mnoId: number | null
  name: string
  rotatesSenders: boolean
  total: number
  delivered: number
  failed: number
}

interface SenderStat {
  connectionId: number
  sender: string
  total: number
  delivered: number
  failed: number
}

const WINDOWS = [
  { value: '1h', label: 'Last hour' },
  { value: '24h', label: 'Last 24 hours' },
  { value: '7d', label: 'Last 7 days' },
]

const pct = (part: number, total: number) => (total > 0 ? `${((part / total) * 100).toFixed(1)}%` : '-')

function StatCells({ s, groupTotal }: Readonly<{ s: { total: number; delivered: number; failed: number }; groupTotal: number }>) {
  const pending = s.total - s.delivered - s.failed
  return (
    <>
      <td className="py-2 pr-4 text-white">{s.total.toLocaleString()}</td>
      <td className="py-2 pr-4 text-zinc-300">{pct(s.total, groupTotal)}</td>
      <td className="py-2 pr-4 text-emerald-400">{s.delivered.toLocaleString()}</td>
      <td className="py-2 pr-4 text-red-400">{s.failed.toLocaleString()}</td>
      <td className="py-2 pr-4 text-zinc-400">{pending.toLocaleString()}</td>
      <td className="py-2 pr-4 text-white">{pct(s.delivered, s.total)}</td>
    </>
  )
}

const headers = ['Messages', 'Share', 'Delivered', 'Failed', 'Pending', 'Delivery rate']

// What the traffic split actually did: messages from this group's logins by the connection that
// sent them, and by sender on routes that rotate senders.
export function ActualSplit({ groupId }: Readonly<{ groupId: number }>) {
  const [range, setRange] = useState('24h')
  const [loading, setLoading] = useState(true)
  const [routes, setRoutes] = useState<RouteStat[]>([])
  const [senders, setSenders] = useState<SenderStat[]>([])
  const [errorMessage, setErrorMessage] = useState<string | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    setErrorMessage(null)
    try {
      const res = await fetch(`/api/admin/routing-groups/${groupId}/split/actual?window=${range}`)
      const data = await res.json().catch(() => ({}))
      if (res.ok) {
        setRoutes(data.routes)
        setSenders(data.senders)
      } else setErrorMessage(data.error || 'Failed to load the actual split')
    } catch {
      setErrorMessage('Failed to load the actual split')
    } finally {
      setLoading(false)
    }
  }, [groupId, range])

  useEffect(() => {
    load()
  }, [load])

  const total = routes.reduce((sum, r) => sum + r.total, 0)
  const rotating = routes.filter((r) => r.rotatesSenders && r.connectionId !== null)

  return (
    <div className="rounded-2xl border border-white/10 bg-zinc-900/50 p-6">
      <div className="flex flex-wrap items-center justify-between gap-3 mb-1">
        <h2 className="font-semibold text-white flex items-center gap-2">
          <BarChart3 className="h-4 w-4" />
          Actual Split
        </h2>
        <div className="flex items-center gap-2">
          <select
            aria-label="Time window"
            value={range}
            onChange={(e) => setRange(e.target.value)}
            className="px-3 py-1.5 border border-white/10 rounded-lg bg-zinc-800 text-white text-sm"
          >
            {WINDOWS.map((w) => (
              <option key={w.value} value={w.value}>{w.label}</option>
            ))}
          </select>
          <ReloadButton onReload={load} />
        </div>
      </div>
      <p className="text-sm text-zinc-400 mb-5">
        Messages from logins on this routing group, by the provider connection that sent them. A route whose provider
        confirms on acceptance (such as Simpu OTP) counts as delivered once the provider accepts the message, not when
        the handset gets it.
      </p>

      {loading ? (
        <div className="flex items-center justify-center py-8">
          <Loader2 className="h-6 w-6 animate-spin text-zinc-500" />
        </div>
      ) : errorMessage ? (
        <p className="text-sm text-red-400">{errorMessage}</p>
      ) : total === 0 ? (
        <p className="text-sm text-zinc-500">No messages in this window.</p>
      ) : (
        <>
          <div className="overflow-x-auto mb-6">
            <table className="w-full text-sm">
              <thead>
                <tr className="text-left text-zinc-400 border-b border-white/10">
                  <th className="py-2 pr-4 font-medium">Route</th>
                  {headers.map((h) => <th key={h} className="py-2 pr-4 font-medium">{h}</th>)}
                </tr>
              </thead>
              <tbody>
                {routes.map((r) => (
                  <tr key={r.connectionId ?? 'none'} className="border-b border-white/5">
                    <td className="py-2 pr-4 text-white">
                      {r.name}
                      {r.rotatesSenders && (
                        <span className="ml-2 rounded-full bg-sky-500/20 px-2 py-0.5 text-xs text-sky-300">rotating senders</span>
                      )}
                    </td>
                    <StatCells s={r} groupTotal={total} />
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          {rotating.map((r) => {
            const rows = senders.filter((s) => s.connectionId === r.connectionId)
            if (rows.length === 0) return null
            return (
              <div key={r.connectionId} className="mb-6">
                <h3 className="text-sm font-medium text-zinc-300 mb-2">Senders on {r.name}</h3>
                <div className="overflow-x-auto">
                  <table className="w-full text-sm">
                    <thead>
                      <tr className="text-left text-zinc-400 border-b border-white/10">
                        <th className="py-2 pr-4 font-medium">Sender ID</th>
                        {headers.map((h) => <th key={h} className="py-2 pr-4 font-medium">{h}</th>)}
                      </tr>
                    </thead>
                    <tbody>
                      {rows.map((s) => (
                        <tr key={s.sender} className="border-b border-white/5">
                          <td className="py-2 pr-4 font-mono text-white">{s.sender}</td>
                          <StatCells s={s} groupTotal={r.total} />
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            )
          })}
        </>
      )}
    </div>
  )
}
