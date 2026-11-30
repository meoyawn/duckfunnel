import { createMemo, createSignal, For, Show } from "solid-js"
import { type ActiveReport, get } from "../api.ts"
import { LineChart } from "../charts/line-chart.tsx"
import { number, percent } from "../format.ts"
import { RangePicker, rangeQuery } from "../range.tsx"
import { href } from "../router.ts"
import { Empty, Report } from "../ui.tsx"

export function ActivePage(props: { slug: string }) {
  const [source, setSource] = createSignal("")
  const data = createMemo(() =>
    get<ActiveReport>(
      `/api/projects/${props.slug}/active?source=${encodeURIComponent(source())}&${rangeQuery()}`,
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
                  value={source()}
                  onChange={event => setSource(event.currentTarget.value)}
                >
                  <option value="">All, each person once</option>
                  <For each={report().surfaces}>
                    {each => <option value={each.source}>{each.source}</option>}
                  </For>
                </select>
              </label>
            </div>
            <section>
              <h2>Active per day, 7 days and 28 days</h2>
              <LineChart
                label="People active on each day, in the 7 days and in the 28 days that end with it"
                days={report().days.map(each => each.day)}
                series={[
                  {
                    name: "MAU",
                    color: "var(--series-1)",
                    values: report().days.map(each => each.mau),
                  },
                  {
                    name: "WAU",
                    color: "var(--series-2)",
                    values: report().days.map(each => each.wau),
                  },
                  {
                    name: "DAU",
                    color: "var(--series-3)",
                    values: report().days.map(each => each.dau),
                  },
                ]}
              />
              <p class="hint">
                Active means: {report().events.join(", ")}.{" "}
                <Stickiness report={report()} />
              </p>
            </section>
            <section>
              <h2>By surface, at the end of these days</h2>
              <div class="scroll">
                <table>
                  <thead>
                    <tr>
                      <th>Surface</th>
                      <th class="n">DAU</th>
                      <th class="n">WAU</th>
                      <th class="n">MAU</th>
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
                        </tr>
                      )}
                    </For>
                  </tbody>
                </table>
              </div>
              <p class="hint">
                Rows overlap: someone on two surfaces is in both.{" "}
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

/** How many of a month's people come on an average day. */
function Stickiness(props: { report: ActiveReport }) {
  const average = () =>
    props.report.days.reduce((sum, each) => sum + each.dau, 0) /
    Math.max(props.report.days.length, 1)
  return (
    <>
      On an average day, {percent(average(), props.report.days.at(-1)?.mau ?? 0)}{" "}
      of the month's people came.
    </>
  )
}
