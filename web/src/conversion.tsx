/** What the tables of a funnel share, Attribution's and Pages': columns any of which ranks the rows, and rates. */
import type { JSX } from "@solidjs/web"
import { For, Show } from "solid-js"
import type { Money } from "./api.ts"
import { exact, moneys, percent } from "./format.ts"
import { go, url } from "./router.ts"

/** The address with one of its own settings changed; the address keeps them across reloads. */
export function choose(name: string, value: string) {
  const next = new URL(url())
  if (value === "") next.searchParams.delete(name)
  else next.searchParams.set(name, value)
  go(next.href, true)
}

/** The steps a rate column shows, as the first step's share: the first after it and the last. */
export function rated(steps: string[]) {
  return [...new Set([1, steps.length - 1])].filter(step => step >= 1)
}

/** How many numbers a row of the table has. */
export const numbers = (steps: string[]) =>
  steps.length + rated(steps).length + 2

/** The share of the table the column of names takes, in percent; the numbers split the rest evenly. */
const NAMES = 34

/**
 * The table's columns: the names, then the numbers in even columns, the first step's twice as wide for its bar, so
 * the numbers line up on an even grid whatever their headings say.
 */
export function Columns(props: { steps: string[] }) {
  const share = () => (100 - NAMES) / (numbers(props.steps) + 1)
  return (
    <colgroup>
      <col style={{ width: `${NAMES}%` }} />
      <col style={{ width: `${2 * share()}%` }} />
      <col
        span={numbers(props.steps) - 1}
        style={{ width: `${share()}%` }}
      />
    </colgroup>
  )
}

/** What the column of a step ranks by. */
const stepSort = (step: number) => (step === 0 ? "people" : `step${step}`)

/** A column the rows can be ranked by, the most first. */
function Sorter(props: {
  by: string
  sort: string
  title?: string
  children: JSX.Element
}) {
  return (
    <th
      class="n"
      title={props.title}
      aria-sort={props.sort === props.by ? "descending" : undefined}
    >
      <button
        type="button"
        class="sorter"
        aria-pressed={props.sort === props.by ? "true" : "false"}
        onClick={() => choose("sort", props.by)}
      >
        {props.children}
      </button>
    </th>
  )
}

/** The headings of the numbers: every step, the rates, who paid and what. */
export function Heads(props: { steps: string[]; sort: string }) {
  return (
    <>
      <For each={props.steps}>
        {(step, i) => (
          <Sorter by={stepSort(i())} sort={props.sort}>
            {step}
          </Sorter>
        )}
      </For>
      <For each={rated(props.steps)}>
        {step => (
          <Sorter
            by={`rate${step}`}
            sort={props.sort}
            title={`${props.steps[0]} to ${props.steps[step]?.toLowerCase()}: of the people at ${props.steps[0]}, the share at ${props.steps[step]}`}
          >
            % {props.steps[step]?.toLowerCase()}
          </Sorter>
        )}
      </For>
      <Sorter by="paying" sort={props.sort}>
        Paying
      </Sorter>
      <Sorter by="revenue" sort={props.sort}>
        Revenue
      </Sorter>
    </>
  )
}

/** A row's numbers; with most, the first step has a bar as wide as its share of it. */
export function Numbers(props: {
  people: number[]
  paying: number
  revenue: Money[]
  most?: number
}) {
  const first = () => props.people[0] ?? 0
  return (
    <>
      <For each={props.people}>
        {(people, i) => (
          <td class="n">
            <Show
              when={i() === 0 && props.most !== undefined}
              fallback={exact(people)}
            >
              <span class="metered">
                <span class="meter">
                  <i
                    style={{ width: `${(people / (props.most || 1)) * 100}%` }}
                  />
                </span>
                <span>{exact(people)}</span>
              </span>
            </Show>
          </td>
        )}
      </For>
      <For each={rated(props.people.map(String))}>
        {step => (
          <td
            class="n"
            title={`${exact(props.people[step] ?? 0)} of ${exact(first())}`}
          >
            {percent(props.people[step] ?? 0, first())}
          </td>
        )}
      </For>
      <td class="n">{exact(props.paying)}</td>
      <td class="n strong">{moneys(props.revenue)}</td>
    </>
  )
}

/** Whether the rows are ranked by a rate. */
export const byRate = (sort: string) => sort.startsWith("rate")

/** Where the rows too small to rank by a rate start, below the rest. */
export function Fewer(props: { least: number; columns: number }) {
  return (
    <tr class="fewer">
      <td colspan={props.columns}>
        Fewer than {exact(props.least)} people: too few for their rates to say
        much
      </td>
    </tr>
  )
}

/** The fewest people a rate ranks with the rest; the address keeps it. */
export function Least(props: { value: number }) {
  return (
    <label class="filter">
      Rank rates from
      <input
        class="least"
        type="number"
        min="0"
        step="1"
        value={props.value}
        onChange={event => {
          const value = event.currentTarget.valueAsNumber
          if (Number.isInteger(value) && value >= 0)
            choose("min_visitors", String(value))
        }}
      />
      people
    </label>
  )
}

/** The table's own settings, for the request. */
export function asked() {
  const params = new URLSearchParams()
  for (const name of ["sort", "min_visitors"]) {
    const value = url().searchParams.get(name)
    if (value) params.set(name, value)
  }
  return params.toString()
}
