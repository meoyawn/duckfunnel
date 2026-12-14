import { createSignal, For, Show } from "solid-js"
import type { Surface } from "./api.ts"
import { number, percent, systemName, systemVersionName } from "./format.ts"

type Figures = { dau: number; wau: number; mau: number }

/** How many people are active on each surface, and on each operating system of it. */
export const SurfaceTable = (props: {
  surfaces: Surface[]
  everyone: Figures | null
}) => {
  const [opened, setOpened] = createSignal<string[]>([])
  function toggle(key: string) {
    setOpened(all =>
      all.includes(key) ? all.filter(each => each !== key) : [...all, key],
    )
  }
  return (
    <>
      <div class="scroll">
        <table>
          <thead>
            <tr>
              <th>Surface</th>
              <th class="n">Last day</th>
              <th class="n">7 days</th>
              <th class="n">28 days</th>
              <th class="n">Share of everyone</th>
            </tr>
          </thead>
          <tbody>
            <For each={props.surfaces}>
              {surface => (
                <>
                  <Row
                    name={surface.source}
                    figures={surface}
                    everyone={props.everyone}
                  />
                  <Show when={surface.systems.some(each => each.os)}>
                    <For each={surface.systems}>
                      {each => {
                        const key = () => `${surface.source}\0${each.os}`
                        const versions = () => each.versions ?? []
                        const hasVersions = () =>
                          Boolean(each.os) && versions().length > 0
                        const open = () =>
                          hasVersions() && opened().includes(key())
                        return (
                          <>
                            <Row
                              name={systemName(each.os)}
                              figures={each}
                              everyone={props.everyone}
                              system
                              openable={hasVersions()}
                              open={open()}
                              onToggle={() => toggle(key())}
                            />
                            <Show when={open()}>
                              <For each={versions()}>
                                {version => (
                                  <Row
                                    name={
                                      version.osVersion
                                        ? systemVersionName(
                                            each.os,
                                            version.osVersion,
                                          )
                                        : "Not known"
                                    }
                                    unknown={!version.osVersion}
                                    figures={version}
                                    everyone={props.everyone}
                                    version
                                  />
                                )}
                              </For>
                            </Show>
                          </>
                        )
                      }}
                    </For>
                  </Show>
                  <Show when={surface.several.mau > 0}>
                    <Row
                      name="on two systems or more"
                      figures={surface.several}
                      everyone={props.everyone}
                      system
                    />
                  </Show>
                </>
              )}
            </For>
          </tbody>
          <tfoot>
            <Show when={props.everyone}>
              {everyone => (
                <Row
                  name="Everyone, once each"
                  figures={everyone()}
                  everyone={everyone()}
                />
              )}
            </Show>
          </tfoot>
        </table>
      </div>
      <p class="hint">
        Someone on two surfaces, or on two systems, counts in both rows and once
        in everyone, so the rows can add up to more.
      </p>
    </>
  )
}

const Row = (props: {
  name: string
  figures: Figures
  everyone: Figures | null
  system?: boolean
  version?: boolean
  unknown?: boolean
  openable?: boolean
  open?: boolean
  onToggle?: () => void
}) => (
  <tr class={{ system: !!props.system, version: !!props.version }}>
    <th scope="row">
      <Show
        when={props.openable}
        fallback={
          <Show when={props.unknown} fallback={props.name}>
            <span class="unknown">{props.name}</span>
          </Show>
        }
      >
        <button
          type="button"
          class="opener"
          aria-expanded={props.open ? "true" : "false"}
          onClick={() => props.onToggle?.()}
        >
          {props.name}
        </button>
      </Show>
    </th>
    <td class="n">{number(props.figures.dau)}</td>
    <td class="n">{number(props.figures.wau)}</td>
    <td class={["n", { strong: !props.system && !props.version }]}>
      {number(props.figures.mau)}
    </td>
    <td class="n">{percent(props.figures.mau, props.everyone?.mau ?? 0)}</td>
  </tr>
)
