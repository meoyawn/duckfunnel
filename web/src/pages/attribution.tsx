import { createMemo, createSignal, For, Show } from "solid-js"
import { type Attribution, type Config, get } from "../api.ts"
import { deviceName, exact, moneys, percent, systemName } from "../format.ts"
import { RangePicker, rangeQuery } from "../range.tsx"
import { Empty, Report } from "../ui.tsx"

const BREAKDOWNS = [
  ["channel", "Channel"],
  ["source", "Source"],
  ["campaign", "Campaign"],
  ["referrer", "Referring site"],
  ["landing", "First page"],
  ["country", "Country"],
  ["os", "App's system"],
  ["device", "First device"],
] as const

const HEADINGS: Record<string, string> = {
  os: "Where people first had the app",
  device: "What people first came on",
}

function origin(by: string, value: string) {
  if (by === "os") return systemName(value)
  if (by === "device") return deviceName(value)
  return value
}

export function AttributionPage(props: { slug: string; config: Config }) {
  const [by, setBy] = createSignal<string>("channel")
  const [chosen, setChosen] = createSignal("")
  const id = () => chosen() || props.config.funnels[0]?.id || ""
  const data = createMemo(() =>
    get<Attribution>(
      `/api/projects/${props.slug}/attribution?by=${by()}&funnel=${encodeURIComponent(id())}&${rangeQuery()}`,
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
            onChange={event => setBy(event.currentTarget.value)}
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
            <section>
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
                        {step => <th class="n">{step}</th>}
                      </For>
                      <th class="n">Start to end</th>
                      <th class="n">Paid so far</th>
                    </tr>
                  </thead>
                  <tbody>
                    <For each={report().rows}>
                      {row => (
                        <tr>
                          <th scope="row">
                            <Show
                              when={row.origin}
                              fallback={
                                <span class="unknown">
                                  {report().by === "os" ? "no app yet" : "not known"}
                                </span>
                              }
                            >
                              {origin(report().by, row.origin)}
                            </Show>
                          </th>
                          <For each={row.people}>
                            {(people, i) => (
                              <td class="n">
                                <Show when={i() === 0} fallback={exact(people)}>
                                  <span class="meter">
                                    <i
                                      style={{
                                        width: `${(people / Math.max(...report().rows.map(each => each.people[0] ?? 0))) * 100}%`,
                                      }}
                                    />
                                  </span>
                                  {exact(people)}
                                </Show>
                              </td>
                            )}
                          </For>
                          <td class="n">
                            {percent(row.people.at(-1) ?? 0, row.people[0] ?? 0)}
                          </td>
                          <td class="n strong">{moneys(row.revenue)}</td>
                        </tr>
                      )}
                    </For>
                  </tbody>
                </table>
              </div>
              <p class="hint">
                A person counts for the first visit we know of, even one before
                these days. “Paid so far” is everything they have paid to date,
                refunds taken off.
              </p>
            </section>
          </Show>
        )}
      </Report>
    </>
  )
}
