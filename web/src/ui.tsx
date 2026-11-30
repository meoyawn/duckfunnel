import type { JSX } from "@solidjs/web"
import { createSignal, Errored, isPending, Loading, Show } from "solid-js"
import { sentence } from "./api.ts"

/** A page's data: a quiet skeleton at first, the last render while it reloads, the error when it fails. */
export function Report<T>(props: {
  data: () => T
  children: (data: () => T) => JSX.Element
}) {
  return (
    <Errored
      fallback={(error, reset) => (
        <Notice kind="error">
          <p>{sentence(error())}</p>
          <button type="button" class="button" onClick={reset}>
            Try again
          </button>
        </Notice>
      )}
    >
      <Loading fallback={<Skeleton />}>
        <div
          class={{ report: true, reloading: isPending(() => props.data()) }}
          aria-busy={isPending(() => props.data()) ? "true" : "false"}
        >
          {props.children(() => props.data())}
        </div>
      </Loading>
    </Errored>
  )
}

const Skeleton = () => (
  <div class="skeleton" aria-busy="true">
    <span class="visually-hidden">Loading</span>
    <div />
    <div />
    <div />
  </div>
)

export const Notice = (props: {
  kind: "error" | "info"
  children: JSX.Element
}) => (
  <div
    class={["notice", props.kind]}
    role={props.kind === "error" ? "alert" : undefined}
  >
    {props.children}
  </div>
)

export const Empty = (props: { title: string; children: JSX.Element }) => (
  <div class="empty">
    <h3>{props.title}</h3>
    <p>{props.children}</p>
  </div>
)

/** A button that runs something on the server, and says what went wrong. */
export function Act(props: {
  run: () => Promise<unknown>
  children: JSX.Element
  kind?: "primary" | "danger" | "quiet"
  confirm?: string
  disabled?: boolean
  type?: "button" | "submit"
}) {
  const [busy, setBusy] = createSignal(false)
  const [failed, setFailed] = createSignal("")
  async function act() {
    if (props.confirm && !confirm(props.confirm)) return
    setBusy(true)
    setFailed("")
    try {
      await props.run()
    } catch (error) {
      setFailed(sentence(error))
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <button
        type="button"
        class={["button", props.kind]}
        disabled={busy() || props.disabled}
        aria-busy={busy() ? "true" : "false"}
        onClick={act}
      >
        {props.children}
      </button>
      <Show when={failed()}>
        <span class="failed" role="alert">
          {failed()}
        </span>
      </Show>
    </>
  )
}

/** Text that is only useful copied. */
export function Copyable(props: { text: string; label: string }) {
  const [copied, setCopied] = createSignal(false)
  async function copy() {
    await navigator.clipboard.writeText(props.text)
    setCopied(true)
    setTimeout(() => setCopied(false), 2000)
  }
  return (
    <div class="copyable">
      <code>{props.text}</code>
      <button
        type="button"
        class="button"
        aria-label={`Copy ${props.label}`}
        onClick={copy}
      >
        {copied() ? "Copied" : "Copy"}
      </button>
    </div>
  )
}

/** A number next to the one before it. */
export function Change(props: { now: number; before: number }) {
  const ratio = () =>
    props.before === 0 ? null : (props.now - props.before) / props.before
  return (
    <Show when={ratio() !== null} fallback={<span class="change">new</span>}>
      <span
        class={{
          change: true,
          up: (ratio() ?? 0) > 0,
          down: (ratio() ?? 0) < 0,
        }}
      >
        {(ratio() ?? 0) > 0 ? "+" : ""}
        {Math.round((ratio() ?? 0) * 100)}%
        <span class="visually-hidden"> compared with the days before</span>
      </span>
    </Show>
  )
}

/** A project's own logo, or duckfunnel's mark until it has one. */
export const ProjectMark = (props: { logo: string | null }) => (
  <Show when={props.logo} fallback={<Mark />}>
    {logo => <img class="mark" src={logo()} alt="" />}
  </Show>
)

export const Mark = () => (
  <svg class="mark" viewBox="0 0 32 32" aria-hidden="true">
    <rect x="3" y="5" width="26" height="8" rx="4" fill="var(--accent)" />
    <circle cx="22" cy="9" r="1.6" fill="var(--surface)" />
    <rect
      x="7"
      y="15"
      width="18"
      height="6"
      rx="3"
      fill="var(--accent)"
      opacity="0.62"
    />
    <rect x="11" y="23" width="10" height="5" rx="2.5" fill="#f0a51e" />
  </svg>
)
