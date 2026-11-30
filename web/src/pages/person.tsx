import { createMemo, For, refresh, Show } from "solid-js"
import { get, type Person, post } from "../api.ts"
import { when } from "../format.ts"
import { href } from "../router.ts"
import { Act, Report } from "../ui.tsx"
import { Timeline } from "./events.tsx"

export function PersonPage(props: {
  slug: string
  id: string
  canHide: boolean
}) {
  const path = () => `/api/projects/${props.slug}/people/${props.id}`
  const data = createMemo(() => get<Person>(path()))
  async function hide(hidden: boolean) {
    await post(`${path()}/hide`, { hidden })
    refresh(data)
  }
  return (
    <>
      <header class="page-head">
        <h1>Person {props.id.slice(0, 8)}</h1>
        <a href={href(`/p/${props.slug}/events`)}>Events and people</a>
      </header>
      <Report data={data}>
        {person => (
          <>
            <dl class="facts">
              <For
                each={
                  [
                    ["First seen", when(person().firstSeen)],
                    ["Account", person().hasAccount ? "yes" : "no"],
                    ["Came from", person().channel],
                    ["Source", person().source],
                    ["Campaign", person().campaign],
                    ["Referring site", person().referrer],
                    ["First page", person().landing],
                    ["Country", person().country],
                    ["Browsers", String(person().visitors)],
                    ["Installs", String(person().installs)],
                  ] as const
                }
              >
                {([name, value]) => (
                  <Show when={value}>
                    <div>
                      <dt>{name}</dt>
                      <dd>{value}</dd>
                    </div>
                  </Show>
                )}
              </For>
            </dl>
            <Show when={props.canHide}>
              <p class="row actions">
                <Act run={() => hide(!person().hidden)}>
                  {person().hidden
                    ? "Count in reports again"
                    : "Leave out of reports"}
                </Act>
                <span class="hint">
                  {person().hidden
                    ? "This person is not in any report."
                    : "For you and your team: your own visits are not your customers'."}
                </span>
              </p>
            </Show>
            <section>
              <h2>What they did</h2>
              <Timeline events={person().events} />
            </section>
          </>
        )}
      </Report>
    </>
  )
}
