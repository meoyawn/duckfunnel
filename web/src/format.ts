import type { Money } from "./api.ts"

const whole = new Intl.NumberFormat("en")
const compact = new Intl.NumberFormat("en", {
  notation: "compact",
  maximumFractionDigits: 1,
})
const COMPACT_FROM = 10_000
const MINUTE = 60
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

export const number = (value: number) =>
  value < COMPACT_FROM ? whole.format(value) : compact.format(value)

export const exact = (value: number) => whole.format(value)

export function percent(part: number, total: number) {
  if (total === 0) return "–"
  const share = (part / total) * 100
  return `${share > 0 && share < 10 ? share.toFixed(1) : Math.round(share)}%`
}

export function money(value: Money) {
  const format = new Intl.NumberFormat("en", {
    style: "currency",
    currency: value.currency,
  })
  // Stripe's amounts are in the currency's smallest unit, which some currencies do not have.
  const digits = format.resolvedOptions().maximumFractionDigits ?? 2
  return format.format(value.amount / 10 ** digits)
}

export const moneys = (values: Money[]) =>
  values.length === 0 ? "–" : values.map(money).join(" + ")

/** A day that means the same everywhere: the server counts in UTC. */
export const date = (day: string) =>
  new Date(`${day}T00:00:00Z`).toLocaleDateString("en", {
    day: "numeric",
    month: "short",
    timeZone: "UTC",
  })

export const when = (time: string) =>
  new Date(time).toLocaleString("en", {
    day: "numeric",
    month: "short",
    year: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  })

export function duration(seconds: number | null) {
  if (seconds === null) return "–"
  if (seconds < MINUTE) return `${Math.round(seconds)} s`
  if (seconds < HOUR) return `${Math.round(seconds / MINUTE)} min`
  if (seconds < 2 * DAY) return `${(seconds / HOUR).toFixed(1)} h`
  return `${(seconds / DAY).toFixed(1)} days`
}

export const plural = (count: number, one: string) =>
  `${exact(count)} ${one}${count === 1 ? "" : "s"}`

const SYSTEMS: Record<string, string> = {
  ios: "iOS",
  android: "Android",
  macos: "macOS",
  windows: "Windows",
  linux: "Linux",
  chromeos: "ChromeOS",
}

/** An operating system by the name people know it by. */
export const systemName = (os: string) => SYSTEMS[os] ?? (os || "unknown")

/** An operating system and its coarse release version, when known. */
export function systemVersionName(os: string, osVersion?: string | null) {
  if (!os) return osVersion || "unknown"
  if (!osVersion) return systemName(os)
  if (os === "linux") return `Linux · ${osVersion}`
  return `${systemName(os)} ${osVersion}`
}

/** Formats a combined `"os os_version"` string such as `"android 14"`. */
export function combinedSystemName(value: string) {
  const space = value.indexOf(" ")
  if (space < 0) return systemName(value)
  return systemVersionName(value.slice(0, space), value.slice(space + 1))
}

const BROWSERS: Record<string, string> = {
  chrome: "Chrome",
  safari: "Safari",
  firefox: "Firefox",
  edge: "Edge",
  brave: "Brave",
  opera: "Opera",
  samsung: "Samsung Internet",
  yandex: "Yandex",
  vivaldi: "Vivaldi",
  duckduckgo: "DuckDuckGo",
}

export const browserName = (browser: string) =>
  BROWSERS[browser] ??
  (browser ? browser.charAt(0).toUpperCase() + browser.slice(1) : "Not known")

/** Devices as they read best: in a hand, then on a desk, then the rest. */
export const DEVICES = ["phone", "tablet", "desktop", "tv", "other"]

const DEVICE_NAMES: Record<string, string> = {
  phone: "Phone",
  tablet: "Tablet",
  desktop: "Desktop",
  tv: "TV",
  other: "Other",
}

export const deviceName = (device: string) =>
  DEVICE_NAMES[device] ?? (device || "Not known")

/** A device keeps its color on every page; the first color is everyone's. */
export function deviceColor(device: string) {
  const slot = DEVICES.indexOf(device)
  return slot < 0 ? "var(--control)" : `var(--series-${slot + 2})`
}

/** Devices in their order, the unknown last. */
export const byDevice = <T>(all: T[], device: (each: T) => string) =>
  all.toSorted((a, b) => rank(device(a)) - rank(device(b)))

const rank = (device: string) => {
  const slot = DEVICES.indexOf(device)
  return slot < 0 ? DEVICES.length : slot
}

/** Minutes ago, for something that is going on. */
export function ago(time: string) {
  const minutes = Math.floor((Date.now() - new Date(time).getTime()) / 60_000)
  return minutes < 1 ? "just now" : `${exact(minutes)} min`
}
