import type { JSX } from "@solidjs/web"
import { createMemo, createSignal, For, Show } from "solid-js"
import {
  type Attribution,
  type AttributionLink,
  type Config,
  get,
  type Money,
} from "../api.ts"
import {
  browserName,
  combinedSystemName,
  deviceName,
  exact,
  moneys,
  percent,
  systemName,
} from "../format.ts"
import { RangePicker, rangeQuery } from "../range.tsx"
import { go, url } from "../router.ts"
import { Empty, Report } from "../ui.tsx"

const BREAKDOWNS = [
  ["channel", "Channel"],
  ["source", "Source"],
  ["campaign", "Campaign"],
  ["referrer", "Referring site"],
  ["landing", "First page"],
  ["country", "Country"],
  ["os", "App's system"],
  ["os_version", "App's OS version"],
  ["browser", "Browser"],
  ["device", "First device"],
] as const

/** Breakdowns by the first visit, which some people have none of on record. */
const TOUCHES = new Set(["channel", "source", "campaign", "referrer", "landing"])

const HEADINGS: Record<string, string> = {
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

/** The address with one of its own settings changed; the address keeps them across reloads. */
function choose(name: string, value: string) {
  const next = new URL(url())
  next.searchParams.set(name, value)
  go(next.href, true)
}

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

/** A column the rows can be ranked by, the most first. */
function Sorter(props: { by: string; sort: string; children: JSX.Element }) {
  return (
    <th
      class="n"
      aria-sort={props.sort === props.by ? "descending" : undefined}
    >
      <button
        type="button"
        class="sorter"
        aria-pressed={props.sort === props.by ? "true" : "false"}
        onClick={() => choose("sort", props.by)}
      >
        {props.children}
      </button>
    </th>
  )
}

function Numbers(props: {
  people: number[]
  paying: number
  revenue: Money[]
  most: number
}) {
  return (
    <>
      <For each={props.people}>
        {(people, i) => (
          <td class="n">
            <Show when={i() === 0} fallback={exact(people)}>
              <span class="meter">
                <i style={{ width: `${(people / props.most) * 100}%` }} />
              </span>
              {exact(people)}
            </Show>
          </td>
        )}
      </For>
      <td class="n">
        {percent(props.people.at(-1) ?? 0, props.people[0] ?? 0)}
      </td>
      <td class="n">{exact(props.paying)}</td>
      <td class="n strong">{moneys(props.revenue)}</td>
    </>
  )
}

export function AttributionPage(props: { config: Config }) {
  const by = () => url().searchParams.get("by") || "channel"
  const sort = () => url().searchParams.get("sort") ?? ""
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
      `/api/attribution?by=${encodeURIComponent(by())}&sort=${encodeURIComponent(sort())}&funnel=${encodeURIComponent(id())}&${rangeQuery()}`,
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
              <h2>
                {HEADINGS[report().by] ?? "Where people first came from"}
              </h2>
              <div class="scroll">
                <table class="attribution">
                  <thead>
                    <tr>
                      <th>
                        {BREAKDOWNS.find(each => each[0] === report().by)?.[1]}
                      </th>
                      <For each={report().steps}>
                        {(step, i) => (
                          <Show
                            when={i() === 0}
                            fallback={<th class="n">{step}</th>}
                          >
                            <Sorter by="people" sort={report().sort}>
                              {step}
                            </Sorter>
                          </Show>
                        )}
                      </For>
                      <th class="n">Start to end</th>
                      <Sorter by="paying" sort={report().sort}>
                        Paying
                      </Sorter>
                      <Sorter by="revenue" sort={report().sort}>
                        Revenue
                      </Sorter>
                    </tr>
                  </thead>
                  <tbody>
                    <For each={report().rows}>
                      {row => {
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
                            <tr>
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
                                  <tr class="came-by">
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
                                  <td colspan={report().steps.length + 4}>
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
                    <tr>
                      <th scope="row">All</th>
                      <For each={report().steps}>
                        {(_, i) => (
                          <td class="n">
                            {exact(
                              report().rows.reduce(
                                (all, row) => all + (row.people[i()] ?? 0),
                                0,
                              ),
                            )}
                          </td>
                        )}
                      </For>
                      <td class="n">
                        {percent(
                          report().rows.reduce(
                            (all, row) => all + (row.people.at(-1) ?? 0),
                            0,
                          ),
                          report().rows.reduce(
                            (all, row) => all + (row.people[0] ?? 0),
                            0,
                          ),
                        )}
                      </td>
                      <td class="n">
                        {exact(
                          report().rows.reduce((all, row) => all + row.paying, 0),
                        )}
                      </td>
                      <td class="n strong">
                        {moneys(sum(report().rows.map(row => row.revenue)))}
                      </td>
                    </tr>
                  </tfoot>
                </table>
              </div>
              <p class="hint">
                A person counts for the first visit we know of, even one before
                these days. Paying and Revenue are who paid in these days and
                what they paid, refunds taken off, whenever they first came;
                Unknown is people with no first visit on record, so the total is
                the overview’s revenue. Search engines don’t pass on what was
                searched for.
              </p>
            </section>
          </Show>
        )}
      </Report>
    </>
  )
}
