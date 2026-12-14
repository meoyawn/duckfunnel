import { For, Show } from "solid-js"
import type { BrowserShare, DeviceShare } from "./api.ts"
import {
  browserName,
  byDevice,
  deviceColor,
  deviceName,
  number,
  percent,
} from "./format.ts"

/** Phones, tablets and computers side by side: who visited on each, and who is active on each. */
export const DeviceTable = (props: {
  devices: DeviceShare[]
  visitors: number
  active: number
}) => {
  const rows = () => byDevice(props.devices, each => each.device)
  const most = (key: "visitors" | "mau") =>
    Math.max(1, ...props.devices.map(each => each[key]))
  return (
    <>
      <div class="scroll">
        <table class="devices">
          <thead>
            <tr>
              <th>Device</th>
              <th class="n">Visitors</th>
              <th class="n">Share of visitors</th>
              <th class="n">Active in 28 days</th>
              <th class="n">Share of active</th>
            </tr>
          </thead>
          <tbody>
            <For each={rows()}>
              {row => (
                <tr>
                  <th scope="row">
                    <span class="device-name">
                      <i
                        class="swatch"
                        style={{ background: deviceColor(row.device) }}
                        aria-hidden="true"
                      />
                      <Show
                        when={row.device}
                        fallback={<span class="unknown">Not known</span>}
                      >
                        {deviceName(row.device)}
                      </Show>
                    </span>
                  </th>
                  <td class="n">{number(row.visitors)}</td>
                  <td class="n">
                    <Share
                      part={row.visitors}
                      of={props.visitors}
                      most={most("visitors")}
                      color={deviceColor(row.device)}
                    />
                  </td>
                  <td class="n">{number(row.mau)}</td>
                  <td class="n">
                    <Share
                      part={row.mau}
                      of={props.active}
                      most={most("mau")}
                      color={deviceColor(row.device)}
                    />
                  </td>
                </tr>
              )}
            </For>
          </tbody>
        </table>
      </div>
      <p class="hint">
        Someone on two devices counts on both rows, so the shares can add up to
        more than all. “Not known” is mostly people on an app from before it
        said.
      </p>
    </>
  )
}

const Share = (props: {
  part: number
  of: number
  most: number
  color: string
}) => (
  <span class="share-pair">
    <span class="meter">
      <i
        style={{
          width: `${(props.part / props.most) * 100}%`,
          background: props.color,
        }}
      />
    </span>
    <span class="share">{percent(props.part, props.of)}</span>
  </span>
)

/** People per device, in a line. */
export const DeviceCounts = (props: {
  devices: { device: string; people: number }[]
}) => (
  <For each={byDevice(props.devices, each => each.device)}>
    {each => (
      <span>
        {deviceName(each.device)} {number(each.people)}
      </span>
    )}
  </For>
)

/** Browsers side by side: who visited on each, and who is active on each. */
export const BrowserTable = (props: {
  browsers: BrowserShare[]
  visitors: number
  active: number
}) => {
  const most = (key: "visitors" | "mau") =>
    Math.max(1, ...props.browsers.map(each => each[key]))
  return (
    <div class="scroll">
      <table class="devices">
        <thead>
          <tr>
            <th>Browser</th>
            <th class="n">Visitors</th>
            <th class="n">Share of visitors</th>
            <th class="n">Active in 28 days</th>
            <th class="n">Share of active</th>
          </tr>
        </thead>
        <tbody>
          <For each={props.browsers}>
            {(row, i) => {
              const color = () =>
                `var(--series-${Math.min(i() + 1, 6)})`
              return (
                <tr>
                  <th scope="row">{browserName(row.browser)}</th>
                  <td class="n">{number(row.visitors)}</td>
                  <td class="n">
                    <Share
                      part={row.visitors}
                      of={props.visitors}
                      most={most("visitors")}
                      color={color()}
                    />
                  </td>
                  <td class="n">{number(row.mau)}</td>
                  <td class="n">
                    <Share
                      part={row.mau}
                      of={props.active}
                      most={most("mau")}
                      color={color()}
                    />
                  </td>
                </tr>
              )
            }}
          </For>
        </tbody>
      </table>
    </div>
  )
}
