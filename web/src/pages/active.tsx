import { createMemo, createSignal, For, Show } from "solid-js"
import { type ActiveReport, get } from "../api.ts"
import { LineChart } from "../charts/line-chart.tsx"
import {
  byDevice,
  DEVICES,
  deviceColor,
  deviceName,
  percent,
  systemName,
} from "../format.ts"
import { RangePicker, rangeQuery } from "../range.tsx"
import { href } from "../router.ts"
import { SurfaceTable } from "../surfaces.tsx"
import { Empty, Report } from "../ui.tsx"

export function ActivePage(props: { slug: string }) {
  const [surface, setSurface] = createSignal("")
  const [device, setDevice] = createSignal("")
  const [split, setSplit] = createSignal<Split>("")
  const [measure, setMeasure] = createSignal<Measure>("mau")
  const data = createMemo(() =>
    get<ActiveReport>(
      `/api/projects/${props.slug}/active?${surfaceQuery(surface())}&device=${device()}&split=${split()}&${rangeQuery()}`,
    ),
  )
  return (
    <>
      <header class="page-head">
        <h1>Active people</h1>
        <RangePicker />
      </header>
      <Report data={data}>
        {report => (
          <Show
            when={report().events.length > 0}
            fallback={
              <Empty title="No event means someone is active yet">
                Choose which events do, under Settings. A core action is best:
                the thing people come to the product for.
              </Empty>
            }
          >
            <div class="filters">
              <label class="filter">
                Surface
                <select
                  value={surface()}
                  onChange={event => setSurface(event.currentTarget.value)}
                >
                  <option value="">All, each person once</option>
                  <For each={report().surfaces}>
                    {each => (
                      <>
                        <option value={each.source}>{each.source}</option>
                        <For each={each.systems.filter(system => system.os)}>
                          {system => (
                            <option value={`${each.source} ${system.os}`}>
                              {each.source}, {systemName(system.os)}
                            </option>
                          )}
                        </For>
                      </>
                    )}
                  </For>
                </select>
              </label>
              <label class="filter">
                Device
                <select
                  value={device()}
                  onChange={event => setDevice(event.currentTarget.value)}
                >
                  <option value="">All</option>
                  <For each={DEVICES}>
                    {each => <option value={each}>{deviceName(each)}</option>}
                  </For>
                </select>
              </label>
              <label class="filter">
                Split by
                <select
                  value={split()}
                  onChange={event =>
                    setSplit(event.currentTarget.value as Split)
                  }
                >
                  <option value="">Nothing</option>
                  <option value="device">Device</option>
                  <option value="os">Operating system</option>
                  <option value="source">Surface</option>
                </select>
              </label>
              <Show when={split()}>
                <label class="filter">
                  Count
                  <select
                    value={measure()}
                    onChange={event =>
                      setMeasure(event.currentTarget.value as Measure)
                    }
                  >
                    <For each={MEASURES}>
                      {([value, name]) => <option value={value}>{name}</option>}
                    </For>
                  </select>
                </label>
              </Show>
            </div>
            <section>
              <h2>
                {split()
                  ? `${MEASURES.find(each => each[0] === measure())?.[1]} by ${SPLITS[split()]}`
                  : "Active per day, 7 days and 28 days"}
              </h2>
              <Show
                when={report().parts.length > 0}
                fallback={
                  <Empty title="Nobody was active in these days">
                    Pick more days, another surface or another device.
                  </Empty>
                }
              >
                <LineChart
                  label="People active on each day, in the 7 days and in the 28 days that end with it"
                  days={report().parts[0]?.days.map(each => each.day) ?? []}
                  series={
                    split()
                      ? parts(report(), split(), measure())
                      : measures(report())
                  }
                />
              </Show>
              <p class="hint">
                Active means: {report().events.join(", ")}.{" "}
                {split() ? (
                  "Someone active in two parts is in both lines."
                ) : (
                  <Stickiness report={report()} />
                )}
              </p>
            </section>
            <section>
              <h2>By surface, at the end of these days</h2>
              <SurfaceTable
                surfaces={report().surfaces}
                everyone={report().everyone}
              />
              <p class="hint">
                <a href={href(`/p/${props.slug}/retention`)}>
                  Who comes back, week by week
                </a>
              </p>
            </section>
          </Show>
        )}
      </Report>
    </>
  )
}

const MEASURES = [
  ["mau", "MAU"],
  ["wau", "WAU"],
  ["dau", "DAU"],
] as const

type Measure = (typeof MEASURES)[number][0]
type Split = "" | "device" | "os" | "source"

const SPLITS: Record<Split, string> = {
  "": "",
  device: "device",
  os: "operating system",
  source: "surface",
}

/** A system keeps its color, whichever others are there. */
const SYSTEM_COLORS = ["ios", "android", "macos", "windows", "linux"]
const LAST_COLOR = 6

const measures = (report: ActiveReport) =>
  MEASURES.map(([key, name], i) => ({
    name,
    color: `var(--series-${i + 1})`,
    values: report.parts[0]?.days.map(each => each[key]) ?? [],
  }))

function parts(report: ActiveReport, split: Split, measure: Measure) {
  if (split === "device")
    return byDevice(report.parts, each => each.part).map(each => ({
      name: deviceName(each.part),
      color: deviceColor(each.part),
      values: each.days.map(day => day[measure]),
    }))
  return report.parts.map((each, i) => {
    const slot = split === "os" ? SYSTEM_COLORS.indexOf(each.part) : i
    return {
      name: split === "os" ? systemName(each.part) : each.part,
      color: `var(--series-${slot < 0 ? LAST_COLOR : Math.min(slot + 1, LAST_COLOR)})`,
      values: each.days.map(day => day[measure]),
    }
  })
}

/** A surface of the list, which is a client and perhaps one of its systems. */
function surfaceQuery(chosen: string) {
  const [source = "", os = ""] = chosen.split(" ")
  return new URLSearchParams({ source, os }).toString()
}

/** How many of a month's people come on an average day. */
function Stickiness(props: { report: ActiveReport }) {
  const days = () => props.report.parts[0]?.days ?? []
  const average = () =>
    days().reduce((sum, each) => sum + each.dau, 0) /
    Math.max(days().length, 1)
  return (
    <>
      On an average day, {percent(average(), days().at(-1)?.mau ?? 0)}{" "}
      of the month's people came.
    </>
  )
}
