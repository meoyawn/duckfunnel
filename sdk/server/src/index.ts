// Tells a duckfunnel server (its openapi.yaml) what a product's people do, as a
// backend: a server client, which may say who someone is and what they paid.
// No dependencies, on any runtime with `fetch`: Node, Bun, Deno. The package is
// its TypeScript source, with nothing a runtime can't strip.
//
//   const client = duckfunnel({ origin: "https://huh.example.com", client: { id, secret } })
//
// A program with an outbox of its own, such as a database table that a job
// drains, sends each row with `send`, which keeps trying until it knows:
// duckfunnel stores the same event ID from the same client once, so sending
// again is always safe. A program without one tracks with a `queue`, which never
// throws or waits, and drops what it can't send:
//
//   const queue = client.queue({ report: logRefusals })
//   queue.track({ id: `signed_up:${userID}`, name: "signed_up", account: userID })
//   await queue.close({ signal: AbortSignal.timeout(5000) })
//
// Give every event an ID derived from what it records, such as its database row,
// so a retry or a backfill of the same history never counts it twice.
import type { Forget, NewEvent, NewEvents, Online } from "./gen/types.ts"

export type Options = {
  /** The server's origin, such as `https://huh.example.com`. */
  origin: string
  /** A server client's ID and secret, as `duckfunnel client` printed them. */
  client: { id: string; secret: string }
  /** Custom `fetch` implementation. */
  fetch?: (url: string, init: RequestInit) => Promise<Response>
  /** How many events go in one request. Default: 500, the most duckfunnel takes. */
  atOnce?: number
}

/**
 * One thing someone did. An event with two of `account`, `email`, `install` and
 * `visitor` makes them one person. `user_agent` is a browser's, never the
 * program's own: duckfunnel drops a library's as a bot's.
 */
export type Event = Omit<NewEvent, "time" | "properties"> & {
  /**
   * When it happened, at most 5 minutes ahead. Default: when duckfunnel receives
   * it. Any time since 2015, so history imports with the times it happened.
   */
  time?: Date
  /** At most 20 snake_case keys. */
  properties?: { [key: string]: string | number | boolean }
}

/** What duckfunnel did with events sent. */
export type Result = {
  /** Stored now. */
  accepted: number
  /** Stored before, under the same ID. */
  duplicate: number
  /** Taken and left out on purpose, as a bot's. */
  dropped: number
  /** Will never be taken, and why. */
  refused: { id: string; reason: string }[]
}

/** Ends a call that keeps trying. Without one, it tries until it knows. */
export type Until = { signal?: AbortSignal }

export type QueueOptions = {
  /** How many events wait at most; more are dropped. Default: 10,000. */
  waiting?: number
  /** How long events wait for others to go with them. Default: 5 seconds. */
  everyMs?: number
  /**
   * Told what became of every send: refused and dropped events, and events lost
   * when the queue closed first. duckfunnel keeps no log of what it refuses, so
   * this is where to see it.
   */
  report?: (result: Result, error?: unknown) => void
}

export type Queue = {
  /** Adds an event to send soon. False when it is dropped: the queue is full or closed. */
  track(event: Event): boolean
  /** Sends what waits and stops, giving up when `signal` ends: what is left then is lost. */
  close(until?: Until): Promise<void>
}

export type Duckfunnel = {
  /**
   * Sends events and keeps trying until it knows what became of every one, or
   * `signal` ends. It throws only when not every event was settled: duckfunnel
   * refused the client itself (`isRefusal`), or `signal` ended first. Then send
   * them all again later: the ones it took are stored once.
   */
  send(events: readonly Event[], until?: Until): Promise<Result>
  /**
   * Says someone is here now. Send it once a minute while they are. It asks once,
   * since a lost one doesn't matter.
   */
  here(who: Online, until?: Until): Promise<void>
  /** Deletes everything known about a person, by exactly one of their IDs. Keeps trying, as `send`. */
  forget(who: Forget, until?: Until): Promise<void>
  /** Sends events in the background, a batch at a time. */
  queue(options?: QueueOptions): Queue
}

/** duckfunnel's refusal, which it will give again. */
export type RefusalError = Error & { status: number; reason: string }

const MOST_AT_ONCE = 500
const REQUEST_MS = 30_000
const FIRST_WAIT_MS = 1000
const LONGEST_WAIT_MS = 60_000

export function isRefusal(error: unknown): error is RefusalError {
  return error instanceof Error && error.name === "DuckfunnelRefusal"
}

function refusal(status: number, reason: string): RefusalError {
  return Object.assign(new Error(`duckfunnel refused with ${status}: ${reason}`), {
    name: "DuckfunnelRefusal",
    status,
    reason,
  })
}

function together(a: Result, b: Result): Result {
  return {
    accepted: a.accepted + b.accepted,
    duplicate: a.duplicate + b.duplicate,
    dropped: a.dropped + b.dropped,
    refused: [...a.refused, ...b.refused],
  }
}

function nothing(): Result {
  return { accepted: 0, duplicate: 0, dropped: 0, refused: [] }
}

function countIn(answer: unknown, key: string): number {
  const count: unknown =
    typeof answer === "object" && answer !== null ? Reflect.get(answer, key) : undefined
  return typeof count === "number" ? count : 0
}

/** `undefined` when it isn't JSON, and so not duckfunnel's own words, such as a proxy's page. */
function jsonIn(text: string): unknown {
  try {
    return JSON.parse(text)
  } catch {
    return undefined
  }
}

function reasonIn(text: string): string {
  const answer = jsonIn(text)
  if (typeof answer === "object" && answer !== null && "error" in answer) return String(answer.error)
  return text.slice(0, 500).trim()
}

/** Waits, or throws as soon as `signal` ends. */
async function sleep(ms: number, signal: AbortSignal | undefined): Promise<void> {
  const { promise, resolve, reject } = Promise.withResolvers<void>()
  function stop() {
    reject(signal?.reason)
  }
  signal?.throwIfAborted()
  const timer = setTimeout(resolve, ms)
  signal?.addEventListener("abort", stop, { once: true })
  try {
    await promise
  } finally {
    clearTimeout(timer)
    signal?.removeEventListener("abort", stop)
  }
}

export function duckfunnel(options: Options): Duckfunnel {
  const call = options.fetch ?? fetch
  const authorization = `Basic ${btoa(
    String.fromCharCode(
      ...new TextEncoder().encode(`${options.client.id}:${options.client.secret}`),
    ),
  )}`
  const atOnce = Math.min(MOST_AT_ONCE, Math.max(1, options.atOnce ?? MOST_AT_ONCE))

  /** Asks once. A `RefusalError` is final; any other error may pass. */
  async function post(path: string, body: string, signal: AbortSignal | undefined): Promise<unknown> {
    const timeout = AbortSignal.timeout(REQUEST_MS)
    const response = await call(new URL(`/v1/${path}`, options.origin).href, {
      method: "POST",
      headers: { authorization, "content-type": "application/json" },
      body,
      signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
    })
    const text = await response.text()
    // It has taken it, whatever it says: sending it again would change nothing.
    if (response.ok) return jsonIn(text)
    const reason = reasonIn(text)
    if (response.status === 429 || response.status >= 500) {
      throw new Error(`duckfunnel answered ${response.status}: ${reason}`)
    }
    throw refusal(response.status, reason)
  }

  /** Posts until duckfunnel has taken it or refused it, or `signal` ends. It waits longer each time. */
  async function settle(path: string, body: unknown, signal: AbortSignal | undefined): Promise<unknown> {
    // Once, and here: what can't be written as JSON never will be.
    const text = JSON.stringify(body)
    for (let wait = FIRST_WAIT_MS; ; wait = Math.min(wait * 2, LONGEST_WAIT_MS)) {
      try {
        return await post(path, text, signal)
      } catch (error) {
        if (isRefusal(error) || signal?.aborted) throw error
      }
      await sleep(wait, signal)
    }
  }

  async function sendBatch(events: NewEvent[], signal: AbortSignal | undefined): Promise<Result> {
    try {
      const stored = await settle("in", { events } satisfies NewEvents, signal)
      return {
        accepted: countIn(stored, "accepted"),
        duplicate: countIn(stored, "duplicate"),
        dropped: countIn(stored, "dropped"),
        refused: [],
      }
    } catch (error) {
      if (!isRefusal(error) || (error.status !== 400 && error.status !== 413)) throw error
      const [first] = events
      if (first && events.length === 1) {
        return { ...nothing(), refused: [{ id: first.id, reason: error.reason }] }
      }
    }
    // One bad event must not take the others with it.
    const half = events.length >> 1
    const left = await sendBatch(events.slice(0, half), signal)
    return together(left, await sendBatch(events.slice(half), signal))
  }

  async function send(events: readonly Event[], until?: Until): Promise<Result> {
    let result = nothing()
    const wire: NewEvent[] = []
    for (const { time, ...event } of events) {
      if (event.id.trim() && event.name.trim()) {
        wire.push({ ...event, ...(time ? { time: time.toISOString() } : {}) })
      } else {
        const reason = "an event needs an ID and a name, so that sending it again is safe"
        result.refused.push({ id: event.id, reason })
      }
    }
    for (let start = 0; start < wire.length; start += atOnce) {
      result = together(result, await sendBatch(wire.slice(start, start + atOnce), until?.signal))
    }
    return result
  }

  function queue({ waiting: most = 10_000, everyMs = 5000, report }: QueueOptions = {}): Queue {
    const stop = new AbortController()
    let waiting: Event[] = []
    let timer: ReturnType<typeof setTimeout> | undefined
    let sending: Promise<void> | undefined
    let closed = false

    function tell(result: Result, error?: unknown) {
      try {
        report?.(result, error)
      } catch {
        // Counting must never be what fails its program.
      }
    }

    async function drain() {
      while (waiting.length > 0 && !stop.signal.aborted) {
        const batch = waiting.slice(0, atOnce)
        waiting = waiting.slice(atOnce)
        try {
          tell(await send(batch, { signal: stop.signal }))
        } catch (error) {
          tell(nothing(), error)
        }
      }
    }

    function start(): Promise<void> {
      clearTimeout(timer)
      timer = undefined
      sending ??= drain().finally(() => {
        sending = undefined
      })
      return sending
    }

    return {
      track(event) {
        if (closed || waiting.length >= most) return false
        waiting.push(event)
        if (waiting.length >= atOnce) void start()
        else timer ??= setTimeout(start, everyMs)
        return true
      },
      async close(until) {
        closed = true
        function giveUp() {
          stop.abort(until?.signal?.reason)
        }
        if (until?.signal?.aborted) giveUp()
        until?.signal?.addEventListener("abort", giveUp, { once: true })
        // What was tracked while a batch was on its way goes after it.
        await start()
        await start()
        until?.signal?.removeEventListener("abort", giveUp)
        if (waiting.length === 0) return
        const lost = waiting.length
        waiting = []
        tell(nothing(), new Error(`duckfunnel: ${lost} events lost: the queue closed first`))
      },
    }
  }

  return {
    send,
    async here(who, until) {
      await post("here", JSON.stringify(who), until?.signal)
    },
    async forget(who, until) {
      await settle("forget", who, until?.signal)
    },
    queue,
  }
}
