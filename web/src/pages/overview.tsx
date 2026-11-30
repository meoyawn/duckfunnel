import { createMemo, For, Show } from "solid-js"
import { get, type Overview } from "../api.ts"
import { FunnelSteps } from "../charts/funnel-steps.tsx"
import { LineChart } from "../charts/line-chart.tsx"
import { date, moneys, number, percent } from "../format.ts"
import { RangePicker, rangeQuery } from "../range.tsx"
import { href } from "../router.ts"
import { Change, Empty, Report } from "../ui.tsx"

export function OverviewPage(props: { slug: string }) {
  const data = createMemo(() =>
    get<Overview>(`/api/projects/${props.slug}/overview?${rangeQuery()}`),
  )
  return (
    <>
      <header class="page-head">
        <h1>Overview</h1>
        <RangePicker />
      </header>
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

            <section>
              <h2>Visitors per day</h2>
              <LineChart
                label={`Visitors per day from ${date(report().from)} to ${date(report().to)}`}
                days={report().dailyVisitors.map(each => each.day)}
                series={[
                  {
                    name: "Visitors",
                    color: "var(--series-1)",
                    values: report().dailyVisitors.map(each => each.people),
                  },
                ]}
              />
            </section>

            <Show when={report().funnel}>
              {funnel => (
                <section>
                  <div class="section-head">
                    <h2>{funnel().name}</h2>
                    <a href={href(`/p/${props.slug}/funnel`)}>All funnels</a>
                  </div>
                  <FunnelSteps funnel={funnel()} />
                </section>
              )}
            </Show>

            <Show when={report().surfaces.length > 0}>
              <section>
                <h2>Where people are active</h2>
                <div class="scroll">
                  <table>
                    <thead>
                      <tr>
                        <th>Surface</th>
                        <th class="n">Last day</th>
                        <th class="n">7 days</th>
                        <th class="n">28 days</th>
                        <th class="n">Share of all active</th>
                      </tr>
                    </thead>
                    <tbody>
                      <For each={report().surfaces}>
                        {each => (
                          <tr>
                            <th scope="row">{each.source}</th>
                            <td class="n">{number(each.dau)}</td>
                            <td class="n">{number(each.wau)}</td>
                            <td class="n strong">{number(each.mau)}</td>
                            <td class="n">
                              {percent(each.mau, report().active?.mau ?? 0)}
                            </td>
                          </tr>
                        )}
                      </For>
                    </tbody>
                  </table>
                </div>
                <p class="hint">
                  Someone active on two surfaces is in both rows, and once in
                  the totals above.
                </p>
              </section>
            </Show>
          </Show>
        )}
      </Report>
    </>
  )
}
