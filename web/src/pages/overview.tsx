import { createMemo, For, Show } from "solid-js"
import { get, type Overview } from "../api.ts"
import { FunnelSteps } from "../charts/funnel-steps.tsx"
import { LineChart } from "../charts/line-chart.tsx"
import { BrowserTable, DeviceTable } from "../devices.tsx"
import {
  byDevice,
  date,
  deviceColor,
  deviceName,
  moneys,
  number,
} from "../format.ts"
import { OnlineNow } from "../online.tsx"
import { RangePicker, rangeQuery } from "../range.tsx"
import { href } from "../router.ts"
import { SurfaceTable } from "../surfaces.tsx"
import { Change, Empty, Report } from "../ui.tsx"

export function OverviewPage() {
  const data = createMemo(() => get<Overview>(`/api/overview?${rangeQuery()}`))
  return (
    <>
      <header class="page-head">
        <h1>Overview</h1>
        <RangePicker />
      </header>
      <OnlineNow />
      <Report data={data}>
        {report => (
          <Show
            when={report().visitors.now > 0 || (report().active?.mau ?? 0) > 0}
            fallback={
              <Empty title="Nothing has arrived in these days">
                Send the first event with a client's ID and secret: make one
                under Settings.
              </Empty>
            }
          >
            <dl class="figures">
              <div>
                <dt>Visitors</dt>
                <dd>
                  {number(report().visitors.now)}{" "}
                  <Change
                    now={report().visitors.now}
                    before={report().visitors.before}
                  />
                </dd>
              </div>
              <For
                each={[
                  { key: "mau" as const, name: "Active in 28 days" },
                  { key: "wau" as const, name: "Active in 7 days" },
                  { key: "dau" as const, name: "Active on the last day" },
                ]}
              >
                {each => (
                  <div>
                    <dt>{each.name}</dt>
                    <dd>
                      {number(report().active?.[each.key] ?? 0)}{" "}
                      <Change
                        now={report().active?.[each.key] ?? 0}
                        before={report().activeBefore?.[each.key] ?? 0}
                      />
                    </dd>
                  </div>
                )}
              </For>
              <div>
                <dt>Revenue</dt>
                <dd>
                  {moneys(report().revenue)}{" "}
                  <Show
                    when={
                      report().revenue.length === 1 &&
                      report().revenueBefore[0]?.currency ===
                        report().revenue[0]?.currency
                    }
                  >
                    <Change
                      now={report().revenue[0]?.amount ?? 0}
                      before={report().revenueBefore[0]?.amount ?? 0}
                    />
                  </Show>
                </dd>
              </div>
            </dl>

            <section class="panel">
              <h2>Visitors per day</h2>
              <LineChart
                label={`Visitors per day from ${date(report().from)} to ${date(report().to)}, all and on each device`}
                days={report().dailyVisitors.map(each => each.day)}
                series={visitorSeries(report().dailyVisitors)}
              />
            </section>

            <Show when={report().funnel}>
              {funnel => (
                <section class="panel">
                  <div class="section-head">
                    <h2>{funnel().name}</h2>
                    <a href={href("/funnel")}>All funnels</a>
                  </div>
                  <FunnelSteps funnel={funnel()} />
                </section>
              )}
            </Show>

            <Show when={report().devices.length > 0}>
              <section class="panel">
                <h2>Phone, tablet or desktop</h2>
                <DeviceTable
                  devices={report().devices}
                  visitors={report().visitors.now}
                  active={report().active?.mau ?? 0}
                />
              </section>
            </Show>

            <Show when={report().browsers.length > 0}>
              <section class="panel">
                <h2>Browsers</h2>
                <BrowserTable
                  browsers={report().browsers}
                  visitors={report().visitors.now}
                  active={report().active?.mau ?? 0}
                />
              </section>
            </Show>

            <Show when={report().surfaces.length > 0}>
              <section class="panel">
                <div class="section-head">
                  <h2>Where people are active</h2>
                  <a href={href("/active")}>Active people</a>
                </div>
                <SurfaceTable
                  surfaces={report().surfaces}
                  everyone={report().active}
                />
              </section>
            </Show>
          </Show>
        )}
      </Report>
    </>
  )
}

/** Everyone, then a line for each device someone visited on. */
function visitorSeries(days: Overview["dailyVisitors"]) {
  const devices = byDevice(
    [...new Set(days.flatMap(each => Object.keys(each.devices)))],
    each => each,
  )
  return [
    {
      name: "All",
      color: "var(--series-1)",
      values: days.map(each => each.people),
    },
    ...devices.map(device => ({
      name: deviceName(device),
      color: deviceColor(device),
      values: days.map(each => each.devices[device] ?? 0),
    })),
  ]
}
