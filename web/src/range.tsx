import { createMemo, For, Show } from "solid-js"
import { go, url } from "./router.ts"

const PRESETS = [7, 30, 90, 365]
const DEFAULT_DAYS = 30
const DAY = 24 * 60 * 60 * 1000

const iso = (time: number) => new Date(time).toISOString().slice(0, 10)

/** The days the address asks for, in UTC as the server counts. */
export function range() {
  const query = url().searchParams
  const from = query.get("from")
  const to = query.get("to")
  if (from && to) return { days: 0, from, to }
  const days = Number(query.get("days")) || DEFAULT_DAYS
  const now = Date.now()
  return { days, from: iso(now - (days - 1) * DAY), to: iso(now) }
}

export const rangeQuery = () => `from=${range().from}&to=${range().to}`

function show(changes: Record<string, string>) {
  const next = new URL(url())
  for (const key of ["days", "from", "to"]) next.searchParams.delete(key)
  for (const [key, value] of Object.entries(changes)) {
    next.searchParams.set(key, value)
  }
  go(next.href, true)
}

/** The one row of filters above everything it scopes. */
export function RangePicker() {
  const shown = createMemo(() => range())
  function custom(changes: { from?: string; to?: string }) {
    const { from, to } = { from: shown().from, to: shown().to, ...changes }
    if (from && to && from <= to) show({ from, to })
  }
  return (
    <div class="range" role="group" aria-label="Days">
      <div class="segments">
        <For each={PRESETS}>
          {days => (
            <button
              type="button"
              aria-pressed={shown().days === days ? "true" : "false"}
              onClick={() => show({ days: String(days) })}
            >
              <Show when={days === 365} fallback={`${days} days`}>
                1 year
              </Show>
            </button>
          )}
        </For>
      </div>
      <label>
        <span class="visually-hidden">From</span>
        <input
          type="date"
          value={shown().from}
          max={shown().to}
          onChange={event => custom({ from: event.currentTarget.value })}
        />
      </label>
      <span aria-hidden="true">to</span>
      <label>
        <span class="visually-hidden">To</span>
        <input
          type="date"
          value={shown().to}
          min={shown().from}
          onChange={event => custom({ to: event.currentTarget.value })}
        />
      </label>
    </div>
  )
}
