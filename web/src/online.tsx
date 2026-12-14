import { createEffect, createSignal, For, Show } from "solid-js"
import { get, type Online, sentence } from "./api.ts"
import { DeviceCounts } from "./devices.tsx"
import {
  ago,
  browserName,
  deviceName,
  exact,
  plural,
  systemName,
  systemVersionName,
} from "./format.ts"
import { href } from "./router.ts"

const EVERY = 15_000
const SHOWN = 8

/** Who has the product in front of them right now. It asks again by itself while the page can be seen. */
export function OnlineNow() {
  const [report, setReport] = createSignal<Online | null>(null)
  const [failed, setFailed] = createSignal("")
  const [open, setOpen] = createSignal(false)
  createEffect(
    () => undefined,
    () => {
      let stopped = false
      async function ask() {
        if (document.hidden) return
        try {
          const answer = await get<Online>("/api/online")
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
  const people = () => report()?.people ?? 0
  const rows = () => report()?.rows ?? []
  const sources = () => report()?.sources ?? []
  const hasDetails = () => rows().length > 0 || sources().length > 0
  const hasBrowsers = () => rows().some(each => each.browser)
  return (
    <section class="panel live-bar" aria-label="Online now">
      <div class="live-head">
        <div class="live-status">
          <span
            class={["live-dot", { active: people() > 0 }]}
            aria-hidden="true"
          />
          <strong class="live-count">{exact(people())}</strong>
          <span class="live-label">online now</span>
        </div>
        <Show when={sources().length > 0}>
          <div class="live-meta">
            <For each={sources()}>
              {each => (
                <span>
                  <b>{each.source}</b> {exact(each.people)}
                </span>
              )}
            </For>
          </div>
        </Show>
        <Show when={(report()?.devices.length ?? 0) > 0}>
          <div class="live-meta live-devices">
            <DeviceCounts devices={report()?.devices ?? []} />
          </div>
        </Show>
        <Show when={hasDetails()}>
          <button
            type="button"
            class="live-toggle"
            aria-expanded={open() ? "true" : "false"}
            onClick={() => setOpen(!open())}
          >
            {open()
              ? "Hide"
              : rows().length > 0
                ? `Who is here`
                : "Breakdown"}
          </button>
        </Show>
      </div>
      <Show when={failed()}>
        <p class="failed live-failed" role="status">
          Not updating: {failed()}
        </p>
      </Show>
      <Show when={open() && hasDetails()}>
        <div class="live-body">
          <Show when={sources().length > 0}>
            <dl class="live-sources">
              <For each={sources()}>
                {each => (
                  <div>
                    <dt>
                      {each.source} <b>{exact(each.people)}</b>
                    </dt>
                    <Show when={each.devices.length > 0}>
                      <dd>
                        <DeviceCounts devices={each.devices} />
                      </dd>
                    </Show>
                    <Show
                      when={each.systems.some(system => system.os)}
                    >
                      <dd>
                        <For each={each.systems.filter(system => system.os)}>
                          {system => (
                            <span>
                              {systemName(system.os)} {exact(system.people)}
                            </span>
                          )}
                        </For>
                      </dd>
                    </Show>
                    <Show when={(each.browsers?.length ?? 0) > 0}>
                      <dd>
                        <For each={each.browsers ?? []}>
                          {browser => (
                            <span>
                              {browserName(browser.browser)}{" "}
                              {exact(browser.people)}
                            </span>
                          )}
                        </For>
                      </dd>
                    </Show>
                  </div>
                )}
              </For>
            </dl>
          </Show>
          <Show when={rows().length > 0}>
            <div class="scroll">
              <table>
                <thead>
                  <tr>
                    <th>Person</th>
                    <th>On</th>
                    <th>Device</th>
                    <th>System</th>
                    <Show when={hasBrowsers()}>
                      <th>Browser</th>
                    </Show>
                    <th>Page</th>
                    <th>Country</th>
                    <th class="n">Here for</th>
                  </tr>
                </thead>
                <tbody>
                  <For each={rows().slice(0, SHOWN)}>
                    {each => (
                      <tr>
                        <th scope="row">
                          <Show
                            when={each.person}
                            fallback={
                              <span class="unknown">no events yet</span>
                            }
                          >
                            {person => (
                              <a href={href(`/people/${person()}`)}>
                                {person().slice(0, 8)}
                              </a>
                            )}
                          </Show>
                        </th>
                        <td>{each.source}</td>
                        <td>{each.device ? deviceName(each.device) : ""}</td>
                        <td>
                          {each.os
                            ? systemVersionName(each.os, each.osVersion)
                            : ""}
                        </td>
                        <Show when={hasBrowsers()}>
                          <td>
                            {each.browser ? browserName(each.browser) : ""}
                          </td>
                        </Show>
                        <td>{each.path}</td>
                        <td>{each.country}</td>
                        <td class="n">{ago(each.since)}</td>
                      </tr>
                    )}
                  </For>
                </tbody>
              </table>
            </div>
            <Show when={rows().length > SHOWN}>
              <p class="hint">
                The latest {SHOWN} of {plural(rows().length, "row")}.
              </p>
            </Show>
          </Show>
        </div>
      </Show>
    </section>
  )
}
