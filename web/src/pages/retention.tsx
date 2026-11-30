import { createMemo, For, Show } from "solid-js"
import { type Cohort, get } from "../api.ts"
import { date, exact, percent, plural } from "../format.ts"
import { Empty, Report } from "../ui.tsx"

export function RetentionPage(props: { slug: string }) {
  const data = createMemo(() =>
    get<Cohort[]>(`/api/projects/${props.slug}/retention?weeks=12`),
  )
  return (
    <>
      <header class="page-head">
        <h1>Retention</h1>
      </header>
      <Report data={data}>
        {report => (
          <Show
            when={report().length > 0}
            fallback={
              <Empty title="Nobody has been active in the last 12 weeks">
                Cohorts appear once people do what counts as active.
              </Empty>
            }
          >
            <section>
              <h2>Weeks people came back</h2>
              <div class="scroll">
                <table class="cohorts">
                  <thead>
                    <tr>
                      <th>First active</th>
                      <th class="n">People</th>
                      <For each={weeks(report())}>
                        {week => (
                          <th class="n">
                            {week === 0 ? "First week" : `+${week}`}
                          </th>
                        )}
                      </For>
                    </tr>
                  </thead>
                  <tbody>
                    <For each={report()}>
                      {cohort => (
                        <tr>
                          <th scope="row">{date(cohort.week)}</th>
                          <td class="n strong">{exact(cohort.people)}</td>
                          <For each={cohort.weeks}>
                            {(people, i) => (
                              <td
                                class="cell"
                                style={{
                                  "--share": `${(people / cohort.people) * 100}%`,
                                }}
                                title={`${people === 1 ? "1 person" : `${exact(people)} people`} of ${exact(cohort.people)}, ${i() === 0 ? "in the first week" : `${plural(i(), "week")} later`}`}
                              >
                                {percent(people, cohort.people)}
                              </td>
                            )}
                          </For>
                        </tr>
                      )}
                    </For>
                  </tbody>
                </table>
              </div>
              <p class="hint">
                Weeks start on Monday, in UTC. The last cell of each row is this
                week, so it still grows.
              </p>
            </section>
          </Show>
        )}
      </Report>
    </>
  )
}

const weeks = (cohorts: Cohort[]) =>
  Array.from(
    { length: Math.max(...cohorts.map(each => each.weeks.length)) },
    (_, i) => i,
  )
