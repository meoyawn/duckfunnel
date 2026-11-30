import { For, Show } from "solid-js"
import type { FunnelReport } from "../api.ts"
import { duration, exact, percent } from "../format.ts"

/** How many people got to each step, as a table whose bars line up. */
export function FunnelSteps(props: { funnel: FunnelReport; full?: boolean }) {
  const first = () => props.funnel.steps[0]?.people ?? 0
  return (
    <div class="scroll">
      <table class="funnel">
        <thead>
          <tr>
            <th>Step</th>
            <th class="wide">
              <span class="visually-hidden">Share of the first step</span>
            </th>
            <th class="n">People</th>
            <th class="n">From the start</th>
            <th class="n">From the step before</th>
            <Show when={props.full}>
              <th class="n">Usually takes</th>
              <th class="n">Everyone who did it</th>
            </Show>
          </tr>
        </thead>
        <tbody>
          <For each={props.funnel.steps}>
            {(step, i) => (
              <tr>
                <th scope="row">{step.label}</th>
                <td class="wide">
                  <div
                    class="bar"
                    title={`${step.label}: ${exact(step.people)} people, ${percent(step.people, first())} of the first step`}
                  >
                    <i
                      style={{
                        width: `${first() === 0 ? 0 : (step.people / first()) * 100}%`,
                      }}
                    />
                  </div>
                </td>
                <td class="n strong">{exact(step.people)}</td>
                <td class="n">{percent(step.people, first())}</td>
                <td class="n">
                  {i() === 0
                    ? "–"
                    : percent(
                        step.people,
                        props.funnel.steps[i() - 1]?.people ?? 0,
                      )}
                </td>
                <Show when={props.full}>
                  <td class="n">{i() === 0 ? "–" : duration(step.medianSeconds)}</td>
                  <td class="n">{exact(step.everyone)}</td>
                </Show>
              </tr>
            )}
          </For>
        </tbody>
      </table>
    </div>
  )
}
