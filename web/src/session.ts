import { createMemo, refresh } from "solid-js"
import { get, type Session } from "./api.ts"

/** Who is signed in, for the whole dashboard. */
export function createSession() {
  const session = createMemo(() => get<Session>("/api/session"))
  function reload() {
    refresh(session)
  }
  return { session, reload }
}

export type SessionState = ReturnType<typeof createSession>
