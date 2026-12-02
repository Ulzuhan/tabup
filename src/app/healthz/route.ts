import { NextResponse } from "next/server";
import { sql } from "drizzle-orm";
import { db } from "@/db";

/**
 * Liveness for the KaiCorp CD probes and the container HEALTHCHECK.
 *
 * 200 only when the database answers a query. `/login` was used before, and it answers
 * 307 without touching the database, so a server that could not open or read its file
 * still looked healthy to the deploy that had just replaced the previous version. No
 * session is read and nothing about anybody is returned.
 */
export function GET() {
  const headers = { "Cache-Control": "no-store" };
  try {
    const row = db.get<{ ok: number }>(sql`SELECT 1 AS ok`);
    if (row?.ok !== 1) throw new Error("unexpected answer");
    return NextResponse.json({ ok: true }, { headers });
  } catch {
    return NextResponse.json({ ok: false }, { status: 503, headers });
  }
}
