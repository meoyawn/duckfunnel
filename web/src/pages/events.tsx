import { createMemo, createSignal, For, Show } from "solid-js"
import { type EventCount, get, type PersonEvent, post, sentence } from "../api.ts"
import {
  browserName,
  deviceName,
  exact,
  money,
  systemVersionName,
  when,
} from "../format.ts"
import { RangePicker, rangeQuery } from "../range.tsx"
import { go, href } from "../router.ts"
import { Empty, Report } from "../ui.tsx"

export function EventsPage() {
  const counts = createMemo(() =>
    get<EventCount[]>(`/api/names?${rangeQuery()}`),
  )
  const recent = createMemo(() => get<PersonEvent[]>("/api/recent"))
  return (
    <>
      <header class="page-head">
        <h1>Events and people</h1>
        <RangePicker />
      </header>
      <FindPerson />
      <Report data={counts}>
        {report => (
          <section class="panel">
            <h2>What arrived</h2>
            <Show
              when={report().length > 0}
              fallback={
                <Empty title="No events in these days">
                  They show up here the moment a client sends them.
                </Empty>
              }
            >
              <div class="scroll">
                <table>
                  <thead>
                    <tr>
                      <th>Event</th>
                      <th>From</th>
                      <th class="n">Times</th>
                      <th class="n">People</th>
                      <th>Last</th>
                    </tr>
                  </thead>
                  <tbody>
                    <For each={report()}>
                      {each => (
                        <tr>
                          <th scope="row">
                            <code>{each.name}</code>
                          </th>
                          <td>{each.source}</td>
                          <td class="n">{exact(each.count)}</td>
                          <td class="n strong">{exact(each.people)}</td>
                          <td>{when(each.last)}</td>
                        </tr>
                      )}
                    </For>
                  </tbody>
                </table>
              </div>
            </Show>
          </section>
        )}
      </Report>
      <Report data={recent}>
        {report => (
          <Show when={report().length > 0}>
            <section class="panel">
              <h2>Latest</h2>
              <Timeline events={report()} showPeople />
            </section>
          </Show>
        )}
      </Report>
    </>
  )
}

/** Finds someone by what support knows: an email address, or an ID. */
function FindPerson() {
  const [query, setQuery] = createSignal("")
  const [failed, setFailed] = createSignal("")
  async function find(event: SubmitEvent) {
    event.preventDefault()
    setFailed("")
    try {
      const { person } = await post<{ person: string }>("/api/people/find", {
        query: query(),
      })
      go(href(`/people/${person}`))
    } catch (error) {
      setFailed(sentence(error))
    }
  }
  return (
    <form class="find" onSubmit={find}>
      <label for="find-person">Find a person</label>
      <div class="row">
        <input
          id="find-person"
          type="search"
          placeholder="Email, account or install ID"
          autocomplete="off"
          value={query()}
          onInput={event => setQuery(event.currentTarget.value)}
        />
        <button type="submit" class="button" disabled={!query().trim()}>
          Find
        </button>
      </div>
      <Show when={failed()}>
        <span class="failed" role="alert">
          {failed()}
        </span>
      </Show>
    </form>
  )
}

export const Timeline = (props: {
  events: PersonEvent[]
  showPeople?: boolean
}) => (
  <div class="scroll">
    <table>
      <thead>
        <tr>
          <th>Time</th>
          <th>Event</th>
          <th>From</th>
          <th>Details</th>
          <Show when={props.showPeople}>
            <th>Person</th>
          </Show>
        </tr>
      </thead>
      <tbody>
        <For each={props.events}>
          {each => (
            <tr>
              <td>{when(each.time)}</td>
              <th scope="row">
                <code>{each.name}</code>
              </th>
              <td>{each.source}</td>
              <td>{details(each)}</td>
              <Show when={props.showPeople}>
                <td>
                  <a href={href(`/people/${each.person}`)}>
                    {each.person.slice(0, 8)}
                  </a>
                </td>
              </Show>
            </tr>
          )}
        </For>
      </tbody>
    </table>
  </div>
)

const details = (event: PersonEvent) =>
  [
    event.path,
    event.channel,
    event.country,
    event.device ? deviceName(event.device) : null,
    event.os ? systemVersionName(event.os, event.osVersion) : null,
    event.browser ? browserName(event.browser) : null,
    event.appVersion ? `v${event.appVersion}` : null,
    event.amount !== null && event.currency
      ? money({ amount: event.amount, currency: event.currency })
      : null,
  ]
    .filter(Boolean)
    .join(" · ")
