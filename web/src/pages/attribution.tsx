import { createMemo, createSignal, For, Show } from "solid-js"
import {
  type Attribution,
  type AttributionLink,
  type Config,
  get,
  type Money,
} from "../api.ts"
import {
  asked,
  byRate,
  Columns,
  choose,
  Fewer,
  Heads,
  Least,
  Numbers,
  numbers,
} from "../conversion.tsx"
import {
  browserName,
  combinedSystemName,
  deviceName,
  exact,
  systemName,
} from "../format.ts"
import { RangePicker, rangeQuery } from "../range.tsx"
import { url } from "../router.ts"
import { Empty, Report } from "../ui.tsx"

const BREAKDOWNS = [
  ["channel", "Channel"],
  ["source", "Source"],
  ["landing_page", "Landing page"],
  ["campaign", "Campaign"],
  ["referrer", "Referring site"],
  ["country", "Country"],
  ["os", "App's system"],
  ["os_version", "App's OS version"],
  ["browser", "Browser"],
  ["device", "First device"],
] as const

/** Breakdowns by the first visit, which some people have none of on record. */
const TOUCHES = new Set([
  "channel",
  "source",
  "campaign",
  "referrer",
  "landing_page",
])

const HEADINGS: Record<string, string> = {
  landing_page: "The first page people came to",
  os: "Where people first had the app",
  os_version: "Which OS release people first had the app on",
  browser: "Which browser people first came in",
  device: "What people first came on",
}

function origin(by: string, value: string) {
  if (by === "os") return systemName(value)
  if (by === "os_version") return combinedSystemName(value)
  if (by === "browser") return browserName(value)
  if (by === "device") return deviceName(value)
  return value
}

/** What a link can say about itself, the most telling first. */
const PARTS = [
  ["referrer", ""],
  ["source", "source"],
  ["campaign", "campaign"],
  ["content", "content"],
  ["term", "term"],
  ["medium", "medium"],
] as const

/** What a link says that the row it is under, and the parts before, do not. */
function parts(link: AttributionLink, under: string) {
  const said = new Set([under])
  return PARTS.flatMap(([key, label]) => {
    const value = link[key]
    if (!value || said.has(value)) return []
    said.add(value)
    return [{ key, label, value }]
  })
}

type Row = Attribution["rows"][number]

/** Tells rows apart: the unknown one has no origin, like the row of people who came by none. */
const key = (row: Row) => (row.unknown ? "\u0000unknown" : row.origin)

/** Every currency's sum. */
function sum(all: Money[][]): Money[] {
  const totals = new Map<string, number>()
  for (const each of all.flat()) {
    totals.set(each.currency, (totals.get(each.currency) ?? 0) + each.amount)
  }
  return [...totals]
    .map(([currency, amount]) => ({ currency, amount }))
    .sort((a, b) => b.amount - a.amount)
}

/** Whether a row's links came by different kinds of place: a split its name does not show. */
const mixed = (row: Row) =>
  new Set(row.links.map(link => link.channel ?? "")).size > 1

const opens = (row: Row) =>
  mixed(row) || row.links.some(link => parts(link, row.origin).length > 0)

/** People the server left out: it sends only the links that brought the most. */
const unlisted = (row: Row) =>
  row.links.reduce(
    (left, link) => left - (link.people[0] ?? 0),
    row.people[0] ?? 0,
  )

/** The most people any row starts with: the bars' full width. */
const most = (report: Attribution) =>
  Math.max(...report.rows.map(each => each.people[0] ?? 0))

/** Whether a row is the first of those too small to rank by a rate. */
const firstSmall = (report: Attribution, i: number) =>
  report.rows[i]?.small === true && report.rows[i - 1]?.small !== true

function Link(props: {
  link: AttributionLink
  under: string
  channels: boolean
}) {
  const said = () => parts(props.link, props.under)
  const channel = () =>
    props.link.channel === props.under ? "" : props.link.channel
  return (
    <Show
      when={said().length > 0}
      fallback={<span class="unknown">{channel() || "not known"}</span>}
    >
      <For each={said()}>
        {(part, i) => (
          <span class="part">
            <Show
              when={i() > 0 || !["referrer", "source"].includes(part.key)}
            >
              <span class="sub">{part.label} </span>
            </Show>
            {part.value}
          </span>
        )}
      </For>
      {/* Links that say the same and came by different kinds of place. */}
      <Show when={props.channels && channel()}>
        <span class="tag">{channel()}</span>
      </Show>
    </Show>
  )
}

/** The rows added up: they split everyone, so they do. */
function All(props: { report: Attribution }) {
  const total = (pick: (row: Row) => number) =>
    props.report.rows.reduce((all, row) => all + pick(row), 0)
  return (
    <tr>
      <th scope="row">All</th>
      <Numbers
        people={props.report.steps.map((_, i) => total(row => row.people[i] ?? 0))}
        paying={total(row => row.paying)}
        revenue={sum(props.report.rows.map(row => row.revenue))}
      />
    </tr>
  )
}

export function AttributionPage(props: { config: Config }) {
  const by = () => url().searchParams.get("by") || "channel"
  const [chosen, setChosen] = createSignal("")
  const [opened, setOpened] = createSignal<string[]>([])
  function toggle(origin: string) {
    setOpened(all =>
      all.includes(origin)
        ? all.filter(each => each !== origin)
        : [...all, origin],
    )
  }
  function split(value: string) {
    setOpened([])
    choose("by", value)
  }
  const id = () => chosen() || props.config.funnels[0]?.id || ""
  const data = createMemo(() =>
    get<Attribution>(
      `/api/attribution?by=${encodeURIComponent(by())}&funnel=${encodeURIComponent(id())}&${asked()}&${rangeQuery()}`,
    ),
  )
  return (
    <>
      <header class="page-head">
        <h1>Attribution</h1>
        <RangePicker />
        <label class="filter">
          By
          <select
            value={by()}
            onChange={event => split(event.currentTarget.value)}
          >
            <For each={BREAKDOWNS}>
              {([value, name]) => <option value={value}>{name}</option>}
            </For>
          </select>
        </label>
        <Show when={props.config.funnels.length > 1}>
          <label class="filter">
            Funnel
            <select
              value={id()}
              onChange={event => setChosen(event.currentTarget.value)}
            >
              <For each={props.config.funnels}>
                {each => <option value={each.id}>{each.name}</option>}
              </For>
            </select>
          </label>
        </Show>
      </header>
      <Report data={data}>
        {report => (
          <Show
            when={report().rows.length > 0}
            fallback={
              <Empty title="Nobody entered this funnel in these days">
                Pick more days, or another funnel.
              </Empty>
            }
          >
            <section class="panel">
              <div class="section-head">
                <h2>
                  {HEADINGS[report().by] ?? "Where people first came from"}
                </h2>
                <Show when={byRate(report().sort)}>
                  <Least value={report().minVisitors} />
                </Show>
              </div>
              <div class="scroll">
                <table class="attribution">
                  <Columns steps={report().steps} />
                  <thead>
                    <tr>
                      <th>
                        {BREAKDOWNS.find(each => each[0] === report().by)?.[1]}
                      </th>
                      <Heads steps={report().steps} sort={report().sort} />
                    </tr>
                  </thead>
                  <tbody>
                    <For each={report().rows}>
                      {(row, i) => {
                        const open = () =>
                          opens(row) && opened().includes(key(row))
                        const name = () => (
                          <Show
                            when={row.origin}
                            fallback={
                              <span class="unknown">
                                {row.unknown
                                  ? "Unknown"
                                  : report().by === "os" ||
                                      report().by === "os_version"
                                    ? "no app yet"
                                    : TOUCHES.has(report().by)
                                      ? "none"
                                      : "not known"}
                              </span>
                            }
                          >
                            {origin(report().by, row.origin)}
                          </Show>
                        )
                        const named = () => (
                          <>
                            {name()}
                            <Show when={row.channel}>
                              <span class="tag">{row.channel}</span>
                            </Show>
                          </>
                        )
                        return (
                          <>
                            <Show when={firstSmall(report(), i())}>
                              <Fewer
                                least={report().minVisitors}
                                columns={numbers(report().steps) + 1}
                              />
                            </Show>
                            <tr class={{ small: row.small === true }}>
                              <th scope="row">
                                <Show when={opens(row)} fallback={named()}>
                                  <button
                                    type="button"
                                    class="opener"
                                    aria-expanded={open() ? "true" : "false"}
                                    onClick={() => toggle(key(row))}
                                  >
                                    {named()}
                                  </button>
                                </Show>
                              </th>
                              <Numbers
                                people={row.people}
                                paying={row.paying}
                                revenue={row.revenue}
                                most={most(report())}
                              />
                            </tr>
                            <Show when={open()}>
                              <For each={row.links}>
                                {link => (
                                  <tr
                                    class={[
                                      "came-by",
                                      { small: link.small === true },
                                    ]}
                                  >
                                    <th scope="row">
                                      <Link
                                        link={link}
                                        under={row.origin}
                                        channels={mixed(row)}
                                      />
                                    </th>
                                    <Numbers
                                      people={link.people}
                                      paying={link.paying}
                                      revenue={link.revenue}
                                      most={most(report())}
                                    />
                                  </tr>
                                )}
                              </For>
                              <Show when={unlisted(row) > 0}>
                                <tr class="came-by">
                                  <td colspan={numbers(report().steps) + 1}>
                                    {exact(unlisted(row))} more by other links
                                  </td>
                                </tr>
                              </Show>
                            </Show>
                          </>
                        )
                      }}
                    </For>
                  </tbody>
                  <tfoot>
                    <All report={report()} />
                  </tfoot>
                </table>
              </div>
              <p class="hint">
                A person counts for the first visit we know of, even one before
                these days. Paying and Revenue are who paid in these days and
                what they paid, refunds taken off, whenever they first came;
                Unknown is people with no first visit on record, or who signed
                up, paid or used the app before it, so the total is the
                overview’s revenue. Rates are shares of the first step.
                Search engines don’t pass on what was searched for.
              </p>
            </section>
          </Show>
        )}
      </Report>
    </>
  )
}
