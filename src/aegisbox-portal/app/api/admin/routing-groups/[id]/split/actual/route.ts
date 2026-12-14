import { NextResponse } from 'next/server'
import { sql } from 'drizzle-orm'
import { db } from '@/lib/db'

// How this group's traffic was actually split over a recent window: messages from logins on this
// routing group, by the connection (provider account) that sent them, with their outcome, and by
// the sender they went out with on routes that rotate senders.
//
// A message's connection is the one on its latest segment that has one; a message whose every
// attempt failed before reaching a provider has none and counts as "not sent". Final status is the
// gateway's: delivered, failed or rejected (counted as failed), anything else is pending.

const WINDOWS: Record<string, number> = { '1h': 1, '24h': 24, '7d': 24 * 7 }

const num = (v: unknown) => Number(v ?? 0) || 0

export async function GET(
  request: Request,
  { params }: { params: Promise<{ id: string }> }
) {
  const { id } = await params
  if (!/^\d+$/.test(id)) {
    return NextResponse.json({ error: 'Invalid ID' }, { status: 400 })
  }
  const groupId = Number(id)
  const window = new URL(request.url).searchParams.get('window') || '24h'
  const hours = WINDOWS[window]
  if (!hours) {
    return NextResponse.json({ error: 'window must be 1h, 24h or 7d' }, { status: 400 })
  }
  const since = new Date(Date.now() - hours * 3600 * 1000)

  try {
    const msgs = sql`
      SELECT m.id,
             m.final_status,
             COALESCE(m.sent_source_addr, m.original_source_addr) AS sender,
             (SELECT ms.mno_connection_id FROM message_segments ms
              WHERE ms.message_id = m.id AND ms.mno_connection_id IS NOT NULL
              ORDER BY ms.id DESC LIMIT 1) AS conn_id
      FROM messages m
      JOIN sp_credentials c ON c.id = m.sp_credential_id
      WHERE c.routing_group_id = ${groupId}
        AND m.submitted_at >= ${since}`
    const counts = sql`
      count(*) AS total,
      count(*) FILTER (WHERE x.final_status = 'delivered') AS delivered,
      count(*) FILTER (WHERE x.final_status IN ('failed', 'rejected')) AS failed`

    const [routeRes, senderRes] = await Promise.all([
      db.execute(sql`
        WITH x AS (${msgs})
        SELECT x.conn_id,
               mc.mno_id,
               mn.name AS mno_name,
               COALESCE(mc.always_use_sender_pool, false) AS rotates_senders,
               ${counts}
        FROM x
        LEFT JOIN mno_connections mc ON mc.id = x.conn_id
        LEFT JOIN mnos mn ON mn.id = mc.mno_id
        GROUP BY x.conn_id, mc.mno_id, mn.name, mc.always_use_sender_pool
        ORDER BY total DESC`),
      db.execute(sql`
        WITH x AS (${msgs})
        SELECT x.conn_id, x.sender, ${counts}
        FROM x
        JOIN mno_connections mc ON mc.id = x.conn_id AND mc.always_use_sender_pool
        GROUP BY x.conn_id, x.sender
        ORDER BY x.conn_id, total DESC`),
    ])

    const routes = routeRes.rows.map((r) => ({
      connectionId: r.conn_id == null ? null : num(r.conn_id),
      mnoId: r.mno_id == null ? null : num(r.mno_id),
      name: r.conn_id == null ? 'Not sent' : `${String(r.mno_name)} (connection ${num(r.conn_id)})`,
      rotatesSenders: Boolean(r.rotates_senders),
      total: num(r.total),
      delivered: num(r.delivered),
      failed: num(r.failed),
    }))
    const senders = senderRes.rows.map((r) => ({
      connectionId: num(r.conn_id),
      sender: String(r.sender),
      total: num(r.total),
      delivered: num(r.delivered),
      failed: num(r.failed),
    }))
    return NextResponse.json({ window, since: since.toISOString(), routes, senders })
  } catch (error) {
    console.error('Error loading the actual traffic split:', error)
    return NextResponse.json({ error: 'Failed to load the actual traffic split' }, { status: 500 })
  }
}
