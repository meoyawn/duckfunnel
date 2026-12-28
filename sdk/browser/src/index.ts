// Sends a website's events to a duckfunnel server (`POST /v1/in` of its
// openapi.yaml) as a public client, straight from the browser. No dependencies,
// and no cookie of its own: the page keeps its visitor ID, a first-party cookie
// say, and hands it over as `install`. It hands the same ID to its own server at
// signup and sign-in, whose server client sends it with the account, so the
// visits before and the person after are one.
//
// Send to a host of your own whose name no blocklist has: ad blockers drop
// requests to hosts such as `analytics.*`. Requests need no preflight, so a page
// that is closing still sends: the client's key goes in the URL, which is fine
// for a public client, whose secret is published anyway.
//
// For bundlers: the package is its TypeScript source.
import type { Forget, NewEvent } from "./gen/types.ts"

export type Properties = { [key: string]: string | number | boolean }

export type Options = {
  /** The ingest origin, such as `https://huh.example.com`. */
  origin: string
  /** A public client's ID and secret, as `duckfunnel client --kind public` printed them. */
  client: { id: string; secret: string }
  /** The browser's visitor ID. Events wait until there is one. */
  install: () => string | undefined
  /** Whether events may go, now. Default: always. */
  allowed?: () => boolean
  /** Events wait this long for others to go with them. Default: 2 seconds. */
  gatherMs?: number
  /** Custom `fetch` implementation. */
  fetch?: typeof fetch
}

export type TrackOptions = {
  /** Makes sending again safe: the same ID from the same client is stored once. Default: a new one. */
  id?: string
  /** When it happened. Default: when duckfunnel receives it, so a wrong clock can't lose it. */
  time?: Date
}

export type Duckfunnel = {
  /** Counts a view of this page: `page_viewed`, with its URL, the referring site and the browser. */
  page(properties?: Properties): void
  /** Counts an event the client may send: register its name, or duckfunnel refuses it. */
  track(name: string, properties?: Properties, options?: TrackOptions): void
  /**
   * Counts `name` once a UTC day for this browser: now, whenever the page is
   * shown again, and every half hour while it stays open. What makes someone
   * active, as `activeEvents` of the project's config.
   */
  daily(name: string): void
  /**
   * Deletes everything `install` sent, and what still waits. False when it couldn't: ask again later.
   * It works when `allowed` says no, since that is often why.
   */
  forget(install: string): Promise<boolean>
  /** Sends what waits, now. */
  flush(): Promise<void>
}

/** What duckfunnel takes from a public client at once. */
const MOST_AT_ONCE = 100
const MOST_WAITING = 300
const TRIES = 3
const DAY_CHECK_MS = 30 * 60 * 1000
/** What `fetch` lets a page that is closing send. */
const KEEPALIVE_BYTES = 60_000

const newID = (): string =>
  typeof crypto !== "undefined" && "randomUUID" in crypto
    ? crypto.randomUUID()
    : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`

const otherSite = (referrer: string): string | undefined => {
  try {
    const from = new URL(referrer)
    return from.host !== location.host ? from.href : undefined
  } catch {
    return undefined
  }
}

type Waiting = { event: NewEvent; tries: number }

export function duckfunnel(options: Options): Duckfunnel {
  const inBrowser = typeof window !== "undefined" && typeof document !== "undefined"
  const send = options.fetch ?? (typeof fetch === "function" ? fetch.bind(globalThis) : undefined)
  const at = (path: string): string => {
    const url = new URL(path, options.origin)
    url.searchParams.set("key", `${options.client.id}:${options.client.secret}`)
    return url.href
  }
  const endpoint = at("/v1/in")
  const allowed = options.allowed ?? (() => true)
  const gatherMs = options.gatherMs ?? 2000
  let waiting: Waiting[] = []
  let timer: ReturnType<typeof setTimeout> | undefined
  let backoffMs = 0
  /** Done when everything on its way has arrived, or is lost. */
  let sending: Promise<unknown> = Promise.resolve()

  const schedule = (afterMs = gatherMs) => {
    if (timer === undefined) timer = setTimeout(() => void flush(false), afterMs)
  }

  const add = (event: NewEvent) => {
    if (!allowed()) return
    if (waiting.length >= MOST_WAITING) return
    waiting.push({ event, tries: 0 })
    schedule()
  }

  // Sends a batch; what may go through again later goes back to wait.
  const post = async (batch: Waiting[], closing: boolean): Promise<void> => {
    const body = JSON.stringify({ events: batch.map((each) => each.event) })
    if (closing && typeof navigator !== "undefined" && typeof navigator.sendBeacon === "function") {
      // A string is text/plain: nothing for a browser to ask about first.
      if (navigator.sendBeacon(endpoint, body)) return
    }
    let status = 0
    try {
      if (send === undefined) return
      const response = await send(endpoint, {
        method: "POST",
        body,
        keepalive: body.length < KEEPALIVE_BYTES,
        credentials: "omit",
        referrerPolicy: "no-referrer",
      })
      status = response.status
      if (status === 200) {
        backoffMs = 0
        return
      }
    } catch {
      // Lost on the way: like a 5xx, it may go again.
    }
    if (status === 400 || status === 413) {
      // One event the client may not send must not take the others with it.
      if (batch.length === 1) return
      const half = Math.ceil(batch.length / 2)
      await post(batch.slice(0, half), closing)
      await post(batch.slice(half), closing)
      return
    }
    if (status === 0 || status === 429 || status >= 500) {
      const again = batch.filter((each) => ++each.tries < TRIES)
      waiting = [...again, ...waiting].slice(0, MOST_WAITING)
      backoffMs = Math.min(Math.max(backoffMs * 2, 2000), 60_000)
    }
  }

  const flush = (closing: boolean): Promise<void> => {
    const sent = sendAll(closing)
    sending = Promise.allSettled([sending, sent]).then(() => undefined)
    return sent
  }

  const sendAll = async (closing: boolean): Promise<void> => {
    clearTimeout(timer)
    timer = undefined
    if (!allowed()) {
      waiting = []
      return
    }
    const install = options.install()
    if (install === undefined || waiting.length === 0) return
    const sent = waiting
    waiting = []
    for (const each of sent) each.event.install ??= install
    for (let start = 0; start < sent.length; start += MOST_AT_ONCE) {
      await post(sent.slice(start, start + MOST_AT_ONCE), closing)
    }
    if (waiting.length > 0) schedule(backoffMs || gatherMs)
  }

  const event = (name: string, properties?: Properties, trackOptions?: TrackOptions): NewEvent => ({
    id: trackOptions?.id ?? newID(),
    name,
    ...(trackOptions?.time ? { time: trackOptions.time.toISOString() } : {}),
    ...(inBrowser ? { url: location.href, user_agent: navigator.userAgent } : {}),
    ...(properties && Object.keys(properties).length > 0 ? { properties } : {}),
  })

  const counted = new Set<string>()

  const forget = async (install: string): Promise<boolean> => {
    // What waits has no install until it goes: until now it was this one's.
    waiting = waiting.filter((each) => (each.event.install ?? install) !== install)
    counted.clear()
    // What is on its way would arrive after the deletion, and stay.
    await sending
    waiting = waiting.filter((each) => each.event.install !== install)
    const body: Forget = { install }
    try {
      if (send === undefined) return false
      const response = await send(at("/v1/forget"), {
        method: "POST",
        body: JSON.stringify(body),
        keepalive: true,
        credentials: "omit",
        referrerPolicy: "no-referrer",
      })
      return response.ok
    } catch {
      return false
    }
  }

  const daily = (name: string) => {
    const check = () => {
      const install = options.install()
      if (install === undefined) return
      const key = `${name}:${install}:${new Date().toISOString().slice(0, 10)}`
      if (counted.has(key)) return
      counted.add(key)
      add(event(name, undefined, { id: key }))
    }
    check()
    if (!inBrowser) return
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "visible") check()
    })
    setInterval(() => {
      if (document.visibilityState === "visible") check()
    }, DAY_CHECK_MS)
  }

  if (inBrowser) {
    const leave = () => void flush(true)
    addEventListener("pagehide", leave)
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "hidden") leave()
    })
  }

  return {
    page(properties) {
      const viewed = event("page_viewed", properties)
      const referrer = inBrowser ? otherSite(document.referrer) : undefined
      add(referrer ? { ...viewed, referrer } : viewed)
    },
    track: (name, properties, trackOptions) => add(event(name, properties, trackOptions)),
    daily,
    forget,
    flush: () => flush(false),
  }
}
