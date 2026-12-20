import { createMemo, createSignal, For, Show } from "solid-js"
import { type Config, type FunnelReport, get } from "../api.ts"
import { FunnelSteps } from "../charts/funnel-steps.tsx"
import { RangePicker, rangeQuery } from "../range.tsx"
import { Empty, Report } from "../ui.tsx"

export function FunnelPage(props: { config: Config }) {
  const [chosen, setChosen] = createSignal("")
  const id = () => chosen() || props.config.funnels[0]?.id || ""
  const data = createMemo(() =>
    id()
      ? get<FunnelReport>(
          `/api/funnel?funnel=${encodeURIComponent(id())}&${rangeQuery()}`,
        )
      : null,
  )
  return (
    <>
      <header class="page-head">
        <h1>Funnel</h1>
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
            when={report()}
            fallback={
              <Empty title="This project has no funnels">
                Add one under Settings.
              </Empty>
            }
          >
            {funnel => (
              <section class="panel">
                <h2>{funnel().name}</h2>
                <FunnelSteps funnel={funnel()} full />
                <p class="hint">
                  <Show
                    when={funnel().anyOrder}
                    fallback={
                      <>
                        People who took the first step in these days, and got
                        to the others in order within {funnel().windowDays}{" "}
                        days.
                      </>
                    }
                  >
                    People who took the first step in these days, and the
                    others in any order within {funnel().windowDays} days: a
                    step counts whoever took it and every step before it.
                    “Usually takes” is from the last of the steps before, for
                    the people who took this one after them.
                  </Show>{" "}
                  “Everyone who did it” also counts people whose earlier steps
                  are not known, such as someone who installed the app and has
                  not signed in.
                </p>
              </section>
            )}
          </Show>
        )}
      </Report>
    </>
  )
}
