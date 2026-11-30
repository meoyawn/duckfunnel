import { createMemo, createSignal, For, onSettled, Show } from "solid-js"
import { date, exact, number } from "../format.ts"

export type Series = { name: string; color: string; values: number[] }

const HEIGHT = 260
const TOP = 12
const BOTTOM = 26
const LEFT = 44
const LABEL = 108
const TICKS = 4

/** The next round number at or above a value, so the axis reads 0, 25, 50 and not 0, 23, 46. */
function roundUp(value: number) {
  if (value <= TICKS) return TICKS
  const step = value / TICKS
  const power = 10 ** Math.floor(Math.log10(step))
  for (const each of [1, 2, 2.5, 5, 10]) {
    if (each * power >= step && Number.isInteger(each * power)) {
      return each * power * TICKS
    }
  }
  return 10 * power * TICKS
}

/** Lines over days, with a crosshair that reads every series at once. */
export function LineChart(props: {
  label: string
  days: string[]
  series: Series[]
}) {
  const [width, setWidth] = createSignal(720)
  const [at, setAt] = createSignal<number | null>(null)
  let frame: HTMLDivElement | undefined

  onSettled(() => {
    if (!frame) return
    const observer = new ResizeObserver(entries => {
      const box = entries[0]?.contentRect
      if (box) setWidth(Math.max(box.width, 240))
    })
    observer.observe(frame)
    return () => observer.disconnect()
  })

  const single = () => props.series.length === 1
  const right = () => (single() ? 12 : LABEL)
  const top = createMemo(() =>
    roundUp(Math.max(0, ...props.series.flatMap(each => each.values))),
  )
  const x = (index: number) =>
    LEFT +
    (index * (width() - LEFT - right())) / Math.max(props.days.length - 1, 1)
  const y = (value: number) =>
    TOP + (HEIGHT - TOP - BOTTOM) * (1 - value / top())
  const path = (values: number[]) =>
    values
      .map((value, i) => `${i === 0 ? "M" : "L"}${x(i).toFixed(1)} ${y(value).toFixed(1)}`)
      .join("")
  const ticks = createMemo(() =>
    Array.from({ length: TICKS + 1 }, (_, i) => (top() / TICKS) * i),
  )
  // Evenly spaced, and counted from the last day, which is the one read most.
  const dates = createMemo(() => {
    const last = props.days.length - 1
    const room = Math.max(Math.floor((width() - LEFT - right()) / 90), 1)
    const every = Math.max(Math.ceil(last / room), 1)
    const count = Math.floor(last / every) + 1
    return Array.from({ length: Math.max(count, 0) }, (_, i) => last - i * every)
  })
  // End labels are pushed apart when lines end close together.
  const ends = createMemo(() => {
    const last = props.days.length - 1
    const placed = props.series
      .map(each => ({ ...each, value: each.values[last] ?? 0 }))
      .map(each => ({ ...each, y: y(each.value) }))
      .sort((a, b) => b.y - a.y)
    let below = HEIGHT - BOTTOM + 6
    for (const each of placed) {
      each.y = Math.min(each.y, below)
      below = each.y - 16
    }
    return placed
  })

  function anchor(index: number) {
    if (index === 0) return "start"
    return single() && index === props.days.length - 1 ? "end" : "middle"
  }
  function point(event: PointerEvent & { currentTarget: SVGSVGElement }) {
    const box = event.currentTarget.getBoundingClientRect()
    const share =
      (event.clientX - box.left - LEFT) / (width() - LEFT - right())
    const last = props.days.length - 1
    setAt(Math.min(last, Math.max(0, Math.round(share * last))))
  }
  function step(event: KeyboardEvent) {
    const move = { ArrowLeft: -1, ArrowRight: 1 }[event.key]
    if (event.key === "Escape") setAt(null)
    if (!move) return
    event.preventDefault()
    const last = props.days.length - 1
    setAt(Math.min(last, Math.max(0, (at() ?? last) + move)))
  }

  return (
    <figure class="chart">
      <Show when={!single()}>
        <figcaption class="legend">
          <For each={props.series}>
            {each => (
              <span>
                <i class="line-key" style={{ background: each.color }} />
                {each.name}
              </span>
            )}
          </For>
        </figcaption>
      </Show>
      <div class="plot" ref={el => (frame = el)}>
        <svg
          width={width()}
          height={HEIGHT}
          role="img"
          aria-label={props.label}
          tabindex="0"
          onPointerMove={point}
          onPointerLeave={() => setAt(null)}
          onBlur={() => setAt(null)}
          onKeyDown={step}
        >
          <For each={ticks()}>
            {tick => (
              <>
                <line
                  class="grid"
                  x1={LEFT}
                  x2={width() - right()}
                  y1={y(tick)}
                  y2={y(tick)}
                />
                <text class="tick" x={LEFT - 8} y={y(tick) + 4} text-anchor="end">
                  {number(tick)}
                </text>
              </>
            )}
          </For>
          <For each={dates()}>
            {index => (
              <text
                class="tick"
                x={x(index)}
                y={HEIGHT - 6}
                text-anchor={anchor(index)}
              >
                {date(props.days[index] ?? "")}
              </text>
            )}
          </For>
          <Show when={at() !== null}>
            <line
              class="crosshair"
              x1={x(at() ?? 0)}
              x2={x(at() ?? 0)}
              y1={TOP}
              y2={HEIGHT - BOTTOM}
            />
          </Show>
          <For each={props.series}>
            {each => (
              <>
                <Show when={single()}>
                  <path
                    d={`${path(each.values)}L${x(each.values.length - 1)} ${y(0)}L${x(0)} ${y(0)}Z`}
                    fill={each.color}
                    opacity="0.1"
                  />
                </Show>
                <path
                  d={path(each.values)}
                  fill="none"
                  stroke={each.color}
                  stroke-width="2"
                  stroke-linejoin="round"
                  stroke-linecap="round"
                />
                <circle
                  class="dot"
                  cx={x(at() ?? each.values.length - 1)}
                  cy={y(each.values[at() ?? each.values.length - 1] ?? 0)}
                  r="4"
                  fill={each.color}
                />
              </>
            )}
          </For>
          <Show when={!single()}>
            <For each={ends()}>
              {each => (
                <text class="end-label" x={width() - LABEL + 12} y={each.y + 4}>
                  {each.name} <tspan class="strong">{number(each.value)}</tspan>
                </text>
              )}
            </For>
          </Show>
        </svg>
        <Show when={at() !== null}>
          <div
            class="tooltip"
            style={{
              left: `${Math.min(Math.max(x(at() ?? 0), 80), width() - 80)}px`,
            }}
          >
            <span>{date(props.days[at() ?? 0] ?? "")}</span>
            <For each={props.series}>
              {each => (
                <div>
                  <i class="line-key" style={{ background: each.color }} />
                  <b>{exact(each.values[at() ?? 0] ?? 0)}</b> {each.name}
                </div>
              )}
            </For>
          </div>
        </Show>
      </div>
      <details class="table-view">
        <summary>Show as a table</summary>
        <div class="scroll">
          <table>
            <thead>
              <tr>
                <th>Day</th>
                <For each={props.series}>{each => <th class="n">{each.name}</th>}</For>
              </tr>
            </thead>
            <tbody>
              <For each={props.days}>
                {(each, i) => (
                  <tr>
                    <td>{date(each)}</td>
                    <For each={props.series}>
                      {line => <td class="n">{exact(line.values[i()] ?? 0)}</td>}
                    </For>
                  </tr>
                )}
              </For>
            </tbody>
          </table>
        </div>
      </details>
    </figure>
  )
}
