import { createMemo, createSignal, For, Show } from "solid-js"
import { type ActiveReport, get, type InstallCohorts } from "../api.ts"
import { LineChart } from "../charts/line-chart.tsx"
import {
  browserName,
  byDevice,
  combinedSystemName,
  DEVICES,
  deviceColor,
  deviceName,
  exact,
  percent,
  systemName,
  systemVersionName,
} from "../format.ts"
import { RangePicker, rangeQuery } from "../range.tsx"
import { href } from "../router.ts"
import { SurfaceTable } from "../surfaces.tsx"
import { Empty, Report } from "../ui.tsx"

export function ActivePage() {
  const [surface, setSurface] = createSignal("")
  const [osVersion, setOsVersion] = createSignal("")
  const [device, setDevice] = createSignal("")
  const [split, setSplit] = createSignal<Split>("")
  const [measure, setMeasure] = createSignal<Measure>("mau")
  const data = createMemo(() =>
    get<ActiveReport>(
      `/api/active?${surfaceQuery(surface(), osVersion())}&device=${device()}&split=${split()}&${rangeQuery()}`,
    ),
  )
  function changeSurface(value: string) {
    setSurface(value)
    setOsVersion("")
  }
  return (
    <>
      <header class="page-head">
        <h1>Active people</h1>
        <RangePicker />
      </header>
      <Report data={data}>
        {report => {
          const versions = () => selectedVersions(report().surfaces, surface())
          return (
            <Show
              when={report().events.length > 0}
              fallback={
                <Empty title="No event means someone is active yet">
                  Choose which events do, under Settings. A core action is
                  best: the thing people come to the product for.
                </Empty>
              }
            >
              <div class="filters">
                <label class="filter">
                  Surface
                  <select
                    value={surface()}
                    onChange={event => changeSurface(event.currentTarget.value)}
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
                <Show when={versions().length > 0}>
                  <label class="filter">
                    OS version
                    <select
                      value={osVersion()}
                      onChange={event => setOsVersion(event.currentTarget.value)}
                    >
                      <option value="">All</option>
                      <For each={versions()}>
                        {version => (
                          <option value={version}>{version}</option>
                        )}
                      </For>
                    </select>
                  </label>
                </Show>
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
                    <option value="os_version">OS version</option>
                    <option value="browser">Browser</option>
                    <option value="app_version">App version</option>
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
              <section class="panel">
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
              <section class="panel">
                <h2>By surface, at the end of these days</h2>
                <SurfaceTable
                  surfaces={report().surfaces}
                  everyone={report().everyone}
                />
                <p class="hint">
                  <a href={href("/retention")}>
                    Who comes back, week by week
                  </a>
                </p>
              </section>
              <Show when={report().cohorts.systems.length > 0}>
                <section class="panel">
                  <h2>App versions by OS</h2>
                  <CohortTable cohorts={report().cohorts} />
                </section>
              </Show>
            </Show>
          )
        }}
      </Report>
    </>
  )
}

const MAX_SHOWN_VERSIONS = 5

function CohortTable(props: { cohorts: InstallCohorts }) {
  const [opened, setOpened] = createSignal<string[]>([])
  const shown = () => props.cohorts.appVersions.slice(0, MAX_SHOWN_VERSIONS)
  const older = () => props.cohorts.appVersions.slice(MAX_SHOWN_VERSIONS)
  function toggle(os: string) {
    setOpened(all =>
      all.includes(os) ? all.filter(each => each !== os) : [...all, os],
    )
  }
  const olderCount = (versions: Record<string, number>) =>
    older().reduce((sum, version) => sum + (versions[version] ?? 0), 0)
  return (
    <>
      <div class="scroll">
        <table class="cohorts-matrix">
          <thead>
            <tr>
              <th>System</th>
              <th class="n">Installs</th>
              <For each={shown()}>{version => <th class="n">{version}</th>}</For>
              <Show when={older().length > 0}>
                <th class="n">Older</th>
              </Show>
            </tr>
          </thead>
          <tbody>
            <For each={props.cohorts.systems}>
              {each => {
                const releases = () => each.releases ?? []
                const canOpen = () => releases().length > 0
                const open = () => canOpen() && opened().includes(each.os)
                const label = () => (each.os ? systemName(each.os) : "Not known")
                return (
                  <>
                    <tr>
                      <th scope="row">
                        <Show
                          when={canOpen()}
                          fallback={
                            <Show
                              when={each.os}
                              fallback={<span class="unknown">Not known</span>}
                            >
                              {label()}
                            </Show>
                          }
                        >
                          <button
                            type="button"
                            class="opener"
                            aria-expanded={open() ? "true" : "false"}
                            onClick={() => toggle(each.os)}
                          >
                            {label()}
                          </button>
                        </Show>
                      </th>
                      <td class="n strong">{exact(each.installs)}</td>
                      <For each={shown()}>
                        {version => (
                          <td class="n">
                            {each.versions[version]
                              ? exact(each.versions[version] ?? 0)
                              : "–"}
                          </td>
                        )}
                      </For>
                      <Show when={older().length > 0}>
                        <td class="n">
                          {olderCount(each.versions) > 0
                            ? exact(olderCount(each.versions))
                            : "–"}
                        </td>
                      </Show>
                    </tr>
                    <Show when={open()}>
                      <For each={releases()}>
                        {release => (
                          <tr class="version">
                            <th scope="row">
                              <Show
                                when={release.osVersion}
                                fallback={<span class="unknown">Not known</span>}
                              >
                                {systemVersionName(each.os, release.osVersion)}
                              </Show>
                            </th>
                            <td class="n">{exact(release.installs)}</td>
                            <For each={shown()}>
                              {version => (
                                <td class="n">
                                  {release.versions[version]
                                    ? exact(release.versions[version] ?? 0)
                                    : "–"}
                                </td>
                              )}
                            </For>
                            <Show when={older().length > 0}>
                              <td class="n">
                                {olderCount(release.versions) > 0
                                  ? exact(olderCount(release.versions))
                                  : "–"}
                              </td>
                            </Show>
                          </tr>
                        )}
                      </For>
                    </Show>
                  </>
                )
              }}
            </For>
          </tbody>
        </table>
      </div>
      <p class="hint">
        Each active install counts once under its latest app version and OS
        release in these days.
      </p>
    </>
  )
}

const MEASURES = [
  ["mau", "MAU"],
  ["wau", "WAU"],
  ["dau", "DAU"],
] as const

type Measure = (typeof MEASURES)[number][0]
type Split =
  | ""
  | "device"
  | "os"
  | "os_version"
  | "browser"
  | "app_version"
  | "source"

const SPLITS: Record<Split, string> = {
  "": "",
  device: "device",
  os: "operating system",
  os_version: "OS version",
  browser: "browser",
  app_version: "app version",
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

function partLabel(split: Split, part: string) {
  if (split === "os") return systemName(part)
  if (split === "os_version") return combinedSystemName(part)
  if (split === "browser") return part ? browserName(part) : "Not known"
  if (split === "app_version") return part ? `v${part}` : "Not known"
  return part
}

function parts(report: ActiveReport, split: Split, measure: Measure) {
  if (split === "device")
    return byDevice(report.parts, each => each.part).map(each => ({
      name: deviceName(each.part),
      color: deviceColor(each.part),
      values: each.days.map(day => day[measure]),
    }))
  const sorted =
    split === "os_version" || split === "browser" || split === "app_version"
      ? report.parts
          .toSorted(
            (a, b) =>
              (b.days.at(-1)?.[measure] ?? 0) - (a.days.at(-1)?.[measure] ?? 0),
          )
          .slice(0, LAST_COLOR)
      : report.parts
  return sorted.map((each, i) => {
    const slot = split === "os" ? SYSTEM_COLORS.indexOf(each.part) : i
    return {
      name: partLabel(split, each.part),
      color: `var(--series-${slot < 0 ? LAST_COLOR : Math.min(slot + 1, LAST_COLOR)})`,
      values: each.days.map(day => day[measure]),
    }
  })
}

function selectedVersions(surfaces: ActiveReport["surfaces"], chosen: string) {
  const [source = "", os = ""] = chosen.split(" ")
  if (!source || !os) return []
  const sys = surfaces
    .find(each => each.source === source)
    ?.systems.find(each => each.os === os)
  return (sys?.versions ?? []).map(each => each.osVersion).filter(Boolean)
}

/** A surface of the list, which is a client and perhaps one of its systems. */
function surfaceQuery(chosen: string, osVersion: string) {
  const [source = "", os = ""] = chosen.split(" ")
  return new URLSearchParams({
    source,
    os,
    os_version: os ? osVersion : "",
  }).toString()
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
