import { createEffect, createSignal, For, Show } from "solid-js"
import { get, type Online, sentence } from "./api.ts"
import { DeviceCounts } from "./devices.tsx"
import { ago, deviceName, exact, plural, systemName } from "./format.ts"
import { href } from "./router.ts"

const EVERY = 15_000
const SHOWN = 8

/** Who has the product in front of them right now. It asks again by itself while the page can be seen. */
export function OnlineNow(props: { slug: string }) {
  const [report, setReport] = createSignal<Online | null>(null)
  const [failed, setFailed] = createSignal("")
  createEffect(
    () => props.slug,
    slug => {
      let stopped = false
      async function ask() {
        if (document.hidden) return
        try {
          const answer = await get<Online>(`/api/projects/${slug}/online`)
          if (stopped) return
          setReport(answer)
          setFailed("")
        } catch (error) {
          if (!stopped) setFailed(sentence(error))
        }
      }
      void ask()
      const timer = setInterval(ask, EVERY)
      document.addEventListener("visibilitychange", ask)
      return () => {
        stopped = true
        clearInterval(timer)
        document.removeEventListener("visibilitychange", ask)
      }
    },
  )
  return (
    <section aria-label="Online now">
      <dl class="figures online">
        <div>
          <dt>Online now</dt>
          <dd>{exact(report()?.people ?? 0)}</dd>
          <dd class="systems">
            <DeviceCounts devices={report()?.devices ?? []} />
          </dd>
        </div>
        <For each={report()?.sources ?? []}>
          {each => (
            <div>
              <dt>{each.source}</dt>
              <dd>{exact(each.people)}</dd>
              <dd class="systems">
                <DeviceCounts devices={each.devices} />
              </dd>
              <dd class="systems">
                <For each={each.systems.filter(system => system.os)}>
                  {system => (
                    <span>
                      {systemName(system.os)} {exact(system.people)}
                    </span>
                  )}
                </For>
              </dd>
            </div>
          )}
        </For>
      </dl>
      <Show when={failed()}>
        <p class="failed" role="status">
          Not updating: {failed()}
        </p>
      </Show>
      <Show when={(report()?.rows.length ?? 0) > 0}>
        <div class="scroll">
          <table>
            <thead>
              <tr>
                <th>Person</th>
                <th>On</th>
                <th>Device</th>
                <th>System</th>
                <th>Page</th>
                <th>Country</th>
                <th class="n">Here for</th>
              </tr>
            </thead>
            <tbody>
              <For each={report()?.rows.slice(0, SHOWN) ?? []}>
                {each => (
                  <tr>
                    <th scope="row">
                      <Show
                        when={each.person}
                        fallback={<span class="unknown">no events yet</span>}
                      >
                        {person => (
                          <a href={href(`/p/${props.slug}/people/${person()}`)}>
                            {person().slice(0, 8)}
                          </a>
                        )}
                      </Show>
                    </th>
                    <td>{each.source}</td>
                    <td>{each.device ? deviceName(each.device) : ""}</td>
                    <td>{each.os ? systemName(each.os) : ""}</td>
                    <td>{each.path}</td>
                    <td>{each.country}</td>
                    <td class="n">{ago(each.since)}</td>
                  </tr>
                )}
              </For>
            </tbody>
          </table>
        </div>
        <Show when={(report()?.rows.length ?? 0) > SHOWN}>
          <p class="hint">
            The latest {SHOWN} of {plural(report()?.rows.length ?? 0, "row")}.
          </p>
        </Show>
      </Show>
    </section>
  )
}
