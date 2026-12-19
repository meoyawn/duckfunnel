import { createMemo, createSignal, For, Show } from "solid-js"
import { type Config, get, type Pages } from "../api.ts"
import {
  asked,
  byRate,
  Columns,
  Fewer,
  Heads,
  Least,
  Numbers,
  numbers,
} from "../conversion.tsx"
import { RangePicker, rangeQuery } from "../range.tsx"
import { Empty, Report } from "../ui.tsx"

/** Whether a row is the first of those too small to rank by a rate. */
const firstSmall = (report: Pages, i: number) =>
  report.rows[i]?.small === true && report.rows[i - 1]?.small !== true

/** Every page people viewed before going on through a funnel, not only the first: Attribution's is the first. */
export function PagesPage(props: { config: Config }) {
  const [chosen, setChosen] = createSignal("")
  const id = () => chosen() || props.config.funnels[0]?.id || ""
  const data = createMemo(() =>
    get<Pages>(
      `/api/pages?funnel=${encodeURIComponent(id())}&${asked()}&${rangeQuery()}`,
    ),
  )
  return (
    <>
      <header class="page-head">
        <h1>Pages</h1>
        <RangePicker />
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
              <Empty title="Nobody viewed a page of this funnel in these days">
                Pick more days, or another funnel.
              </Empty>
            }
          >
            <section class="panel">
              <div class="section-head">
                <h2>Pages viewed before converting</h2>
                <Show when={byRate(report().sort)}>
                  <Least value={report().minVisitors} />
                </Show>
              </div>
              <div class="scroll">
                <table class="attribution">
                  <Columns steps={report().steps} />
                  <thead>
                    <tr>
                      <th>Page</th>
                      <Heads steps={report().steps} sort={report().sort} />
                    </tr>
                  </thead>
                  <tbody>
                    <For each={report().rows}>
                      {(row, i) => (
                        <>
                          <Show when={firstSmall(report(), i())}>
                            <Fewer
                              least={report().minVisitors}
                              columns={numbers(report().steps) + 1}
                            />
                          </Show>
                          <tr class={{ small: row.small === true }}>
                            <th scope="row" class="page">
                              {row.path}
                            </th>
                            <Numbers
                              people={row.people}
                              paying={row.paying}
                              revenue={row.revenue}
                              most={Math.max(
                                ...report().rows.map(each => each.people[0] ?? 0),
                              )}
                            />
                          </tr>
                        </>
                      )}
                    </For>
                  </tbody>
                </table>
              </div>
              <p class="hint">
                Every page people viewed in these days, not only the first they
                came to, and how many of them went on to each step after viewing
                it. A person counts on every page they viewed, so the rows
                overlap and don’t add up: Attribution, by the first page, is the
                one that does. Paying and Revenue are who paid after viewing the
                page, in these days, and what they paid. Rates are shares of the
                first step.
              </p>
            </section>
          </Show>
        )}
      </Report>
    </>
  )
}
