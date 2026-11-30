import { For, Show } from "solid-js"
import type { Surface } from "./api.ts"
import { number, percent, systemName } from "./format.ts"

type Figures = { dau: number; wau: number; mau: number }

/** How many people are active on each surface, and on each operating system of it. */
export const SurfaceTable = (props: {
  surfaces: Surface[]
  everyone: Figures | null
}) => (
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
                    {each => (
                      <Row
                        name={systemName(each.os)}
                        figures={each}
                        everyone={props.everyone}
                        system
                      />
                    )}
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

const Row = (props: {
  name: string
  figures: Figures
  everyone: Figures | null
  system?: boolean
}) => (
  <tr class={{ system: !!props.system }}>
    <th scope="row">{props.name}</th>
    <td class="n">{number(props.figures.dau)}</td>
    <td class="n">{number(props.figures.wau)}</td>
    <td class={["n", { strong: !props.system }]}>
      {number(props.figures.mau)}
    </td>
    <td class="n">{percent(props.figures.mau, props.everyone?.mau ?? 0)}</td>
  </tr>
)
