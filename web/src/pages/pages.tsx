import { createMemo, createSignal, For, Show } from "solid-js"
import { type Config, get, type Pages } from "../api.ts"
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
import { RangePicker, rangeQuery } from "../range.tsx"
import { url } from "../router.ts"
import { Empty, Report } from "../ui.tsx"

/** Which of the pages a payer viewed before paying get the money; the first is the default. */
const CREDITS = [
  ["split", "Split evenly"],
  ["last", "Last page"],
  ["first", "First page"],
] as const

/** Where each payment goes, as the note under the table says it. */
const GOES: Record<string, string> = {
  split:
    "is split evenly over the pages its payer viewed before they first paid, whenever that was; a payer counts as paying on each of them.",
  last:
    "goes whole to the last page its payer viewed before they first paid, whenever that was.",
  first:
    "goes whole to the first page its payer viewed before they first paid, whenever that was.",
}

/** The tabs that say which pages get the money; the address keeps the one picked. */
function Credits(props: { credit: string }) {
  return (
    <div class="filter" role="group" aria-label="Credit each payment">
      Credit each payment
      <div class="segments">
        <For each={CREDITS}>
          {([value, name]) => (
            <button
              type="button"
              aria-pressed={props.credit === value ? "true" : "false"}
              onClick={() => choose("credit", value === "split" ? "" : value)}
            >
              {name}
            </button>
          )}
        </For>
      </div>
    </div>
  )
}

/** Whether a row is the first of those too small to rank by a rate. */
const firstSmall = (report: Pages, i: number) =>
  report.rows[i]?.small === true && report.rows[i - 1]?.small !== true

/** Every page people viewed before going on through a funnel, not only the first: Attribution's is the first. */
export function PagesPage(props: { config: Config }) {
  const credit = () => url().searchParams.get("credit") || "split"
  const [chosen, setChosen] = createSignal("")
  const id = () => chosen() || props.config.funnels[0]?.id || ""
  const data = createMemo(() =>
    get<Pages>(
      `/api/pages?credit=${encodeURIComponent(credit())}&funnel=${encodeURIComponent(id())}&${asked()}&${rangeQuery()}`,
    ),
  )
  return (
    <>
      <header class="page-head">
        <h1>Pages</h1>
        <RangePicker />
        <Credits credit={credit()} />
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
                              <Show
                                when={!row.noPage}
                                fallback={
                                  <span class="unknown">
                                    No page before paying
                                  </span>
                                }
                              >
                                {row.path}
                              </Show>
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
                  <tfoot>
                    <tr>
                      <th scope="row">All</th>
                      <Numbers
                        people={report().all.people}
                        paying={report().all.paying}
                        revenue={report().all.revenue}
                      />
                    </tr>
                  </tfoot>
                </table>
              </div>
              <p class="hint">
                Each payment in these days, refunds taken off,{" "}
                {GOES[report().credit] ?? GOES.split} No page before paying is
                the payers who viewed none, so Revenue adds up to the
                overview’s. The people are everyone who viewed a page in these
                days and how many went on to each step after viewing it: a
                person counts on every page they viewed, so they overlap, and
                All counts each once. Rates are shares of the first step.
              </p>
            </section>
          </Show>
        )}
      </Report>
    </>
  )
}
