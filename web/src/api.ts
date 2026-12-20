export type Role = "owner" | "admin" | "viewer"

export type Project = {
  id: string
  name: string
  /** What the dashboard is called, such as Listenbox Analytics. */
  title: string
  /** Where its logo is. */
  logo: string | null
  role: Role
}

export type Session = {
  user: { id: string; name: string } | null
  project: Project | null
  passkeys: boolean
}

export type Count = { now: number; before: number }

export type Money = { currency: string; amount: number }

export type ActiveDay = { day: string; dau: number; wau: number; mau: number }

export type VersionActive = {
  osVersion: string
  dau: number
  wau: number
  mau: number
}

export type Surface = {
  source: string
  dau: number
  wau: number
  mau: number
  systems: {
    os: string
    dau: number
    wau: number
    mau: number
    versions?: VersionActive[]
  }[]
  several: { dau: number; wau: number; mau: number }
}

/** A browser's visitors in a range, and its active people at its end. */
export type BrowserShare = {
  browser: string
  visitors: number
  dau: number
  wau: number
  mau: number
}

/** A device's visitors in a range, and its active people at its end. */
export type DeviceShare = {
  device: string
  visitors: number
  dau: number
  wau: number
  mau: number
}

export type OnlineDevice = { device: string; people: number }
export type OnlineBrowser = { browser: string; people: number }

export type Online = {
  people: number
  devices: OnlineDevice[]
  browsers?: OnlineBrowser[]
  sources: {
    source: string
    people: number
    systems: { os: string; people: number }[]
    devices: OnlineDevice[]
    browsers?: OnlineBrowser[]
  }[]
  rows: {
    person: string | null
    source: string
    path: string
    country: string
    os: string
    osVersion: string
    browser: string
    device: string
    since: string
  }[]
}

export type FunnelStep = {
  label: string
  people: number
  everyone: number
  medianSeconds: number | null
}

export type FunnelReport = {
  id: string
  name: string
  windowDays: number
  anyOrder: boolean
  steps: FunnelStep[]
}

export type Overview = {
  from: string
  to: string
  visitors: Count
  dailyVisitors: {
    day: string
    people: number
    devices: Record<string, number>
  }[]
  active: ActiveDay | null
  activeBefore: ActiveDay | null
  surfaces: Surface[]
  devices: DeviceShare[]
  browsers: BrowserShare[]
  revenue: Money[]
  revenueBefore: Money[]
  funnel: FunnelReport | null
}

/** A table of a funnel: its steps, and how its rows are ranked. */
type Ranked = {
  funnel: string
  /**
   * What ranks the rows, the most first: people (at the first step), stepN, rateN (the first step's share that
   * reached step N), paying or revenue.
   */
  sort: string
  /** Ranked by a rate, rows with fewer people at the first step go below the rest, marked small. */
  minVisitors: number
  steps: string[]
}

/** What a row counts: the people at each step, who paid and what. */
type Counted = {
  /** Ranked by a rate, too few people at the first step to rank with the rest. */
  small?: boolean
  people: number[]
  paying: number
  revenue: Money[]
}

export type Attribution = Ranked & {
  by: string
  rows: (Counted & {
    origin: string
    /** The people with no first visit on record: always the last row. */
    unknown?: boolean
    /** The kind of place most of a source's people came from. */
    channel?: string
    links: AttributionLink[]
  })[]
}

/** One way people first came: the site a link was on, and the labels it carried. */
export type AttributionLink = Counted & {
  channel?: string
  referrer?: string
  source?: string
  medium?: string
  campaign?: string
  term?: string
  content?: string
}

/**
 * Every page people viewed and then went on through the funnel from: a person counts on each, so the people overlap.
 * Each payer's money goes to the pages they viewed before they first paid, so the revenue adds up.
 */
export type Pages = Ranked & {
  /** Which of those pages get the money: every one an even share (split), or all to the last or the first. */
  credit: string
  rows: (Counted & {
    path: string
    /** The payers who viewed no page before paying: always the last row. */
    noPage?: boolean
  })[]
  /** Everyone the rows count, each once. */
  all: Counted
}

export type ReleaseCohort = {
  osVersion: string
  installs: number
  versions: Record<string, number>
}

export type OSCohort = {
  os: string
  installs: number
  versions: Record<string, number>
  releases?: ReleaseCohort[]
}

export type InstallCohorts = {
  appVersions: string[]
  systems: OSCohort[]
}

export type ActiveReport = {
  events: string[]
  parts: { part: string; days: ActiveDay[] }[]
  everyone: ActiveDay | null
  surfaces: Surface[]
  cohorts: InstallCohorts
}

export type Cohort = { week: string; people: number; weeks: number[] }

export type EventCount = {
  name: string
  source: string
  count: number
  people: number
  last: string
}

export type PersonEvent = {
  time: string
  person: string
  source: string
  name: string
  path: string | null
  channel: string | null
  country: string | null
  os: string | null
  osVersion: string | null
  browser: string | null
  device: string | null
  appVersion: string | null
  amount: number | null
  currency: string | null
}

export type Person = {
  id: string
  hasAccount: boolean
  hidden: boolean
  firstSeen: string
  channel: string | null
  source: string | null
  campaign: string | null
  referrer: string | null
  landing: string | null
  country: string | null
  visitors: number
  installs: number
  events: PersonEvent[]
}

export type Step = { label: string; events: string[]; sources?: string[] }

export type Funnel = {
  id: string
  name: string
  windowDays: number
  anyOrder?: boolean
  steps: Step[]
}

export type Config = {
  visitEvents: string[]
  activeEvents: string[]
  funnels: Funnel[]
  hiddenEmails?: string[]
}

export type Team = {
  members: { id: string; name: string; role: Role; joined: string }[]
  invites: { id: string; label: string; role: Role; expires: string }[]
}

export type Client = {
  id: string
  name: string
  kind: "server" | "public"
  events: string[]
  created: string
  used: string | null
  revoked: boolean
}

export type Token = {
  id: string
  name: string
  program: boolean
  created: string
  expires: string
  used: string | null
}

export type Link = {
  kind: "invite" | "sign-in"
  project: string
  role: string
  user: string
  signedInAs: string
}

export type AuthorizationRequest = {
  program: string
  host: string
  project: string
  /** What the program asks to read, such as Listenbox Analytics. */
  title: string
}

async function call<T>(
  method: string,
  path: string,
  body?: unknown,
): Promise<T> {
  const response = await fetch(path, {
    method,
    headers: body === undefined ? {} : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  }).catch((cause: unknown) => {
    throw new Error("The server cannot be reached. Try again in a moment.", {
      cause,
    })
  })
  const answer: unknown = await response.json().catch(() => null)
  if (response.ok) return answer as T
  const said = (answer as { error?: string } | null)?.error
  throw new Error(said ?? `The server answered ${response.status}.`, {
    cause: response.status,
  })
}

export const get = <T>(path: string) => call<T>("GET", path)

export const post = <T = unknown>(path: string, body: unknown = {}) =>
  call<T>("POST", path, body)

export const put = (path: string, body: unknown) =>
  call<unknown>("PUT", path, body)

export const remove = (path: string) => call<unknown>("DELETE", path)

/** An error's text as a sentence for a person. */
export function sentence(error: unknown) {
  const text = error instanceof Error ? error.message : String(error)
  const first = text.charAt(0).toUpperCase() + text.slice(1)
  return /[.!?]$/.test(first) ? first : `${first}.`
}
