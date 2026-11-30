import type { JSX } from "@solidjs/web"
import {
  createEffect,
  createMemo,
  createSignal,
  For,
  Match,
  Show,
  Switch,
} from "solid-js"
import { type Config, get, post, type Project } from "./api.ts"
import { AccountPage } from "./pages/account.tsx"
import { ActivePage } from "./pages/active.tsx"
import { AttributionPage } from "./pages/attribution.tsx"
import { AuthorizePage } from "./pages/authorize.tsx"
import { EventsPage } from "./pages/events.tsx"
import { FunnelPage } from "./pages/funnel.tsx"
import { JoinPage } from "./pages/join.tsx"
import { OverviewPage } from "./pages/overview.tsx"
import { PersonPage } from "./pages/person.tsx"
import { RetentionPage } from "./pages/retention.tsx"
import { SettingsPage } from "./pages/settings.tsx"
import { SignInPage } from "./pages/sign-in.tsx"
import { follow, go, href, url } from "./router.ts"
import { createSession, type SessionState } from "./session.ts"
import { Empty, Mark, ProjectMark, Report } from "./ui.tsx"

const PAGES = [
  ["", "Overview"],
  ["funnel", "Funnel"],
  ["attribution", "Attribution"],
  ["active", "Active people"],
  ["retention", "Retention"],
  ["events", "Events and people"],
  ["settings", "Settings"],
] as const

/** Roles that may change a project. */
const CHANGES = ["owner", "admin"]

export function App() {
  const state = createSession()
  const segments = createMemo(() =>
    url().pathname.split("/").filter(Boolean).map(decodeURIComponent),
  )
  return (
    <div class="app" onClick={follow}>
      <Report data={state.session}>
        {session => (
          <Switch
            fallback={
              <Show
                when={session().user}
                fallback={
                  <SignInPage
                    passkeys={session().passkeys}
                    onSignedIn={state.reload}
                  />
                }
              >
                {user => (
                  <Shell
                    state={state}
                    user={user().name}
                    projects={session().projects}
                    segments={segments()}
                  />
                )}
              </Show>
            }
          >
            <Match when={segments()[0] === "join" && segments()[1]}>
              {token => <JoinPage token={token()} onJoined={state.reload} />}
            </Match>
            <Match when={url().pathname === "/oauth/authorize"}>
              <Show
                when={session().user}
                fallback={
                  <SignInPage
                    passkeys={session().passkeys}
                    onSignedIn={state.reload}
                  />
                }
              >
                <AuthorizePage />
              </Show>
            </Match>
          </Switch>
        )}
      </Report>
    </div>
  )
}

function Shell(props: {
  state: SessionState
  user: string
  projects: Project[]
  segments: string[]
}) {
  const [open, setOpen] = createSignal(false)
  const project = createMemo(() =>
    props.segments[0] === "p"
      ? props.projects.find(each => each.slug === props.segments[1])
      : props.projects[0],
  )
  const page = () => (props.segments[0] === "p" ? (props.segments[2] ?? "") : "")
  const inAccount = () => props.segments[0] === "account"
  createEffect(
    () => [project()?.name, project()?.logo] as const,
    ([name, logo]) => {
      document.title = name ? `${name} · duckfunnel` : "duckfunnel"
      document
        .querySelector('link[rel="icon"]')
        ?.setAttribute("href", logo ?? "/icon.svg")
    },
  )
  async function leave() {
    await post("/api/sign-out")
    go("/")
    props.state.reload()
  }
  return (
    <div class="shell">
      <a class="skip" href="#content" target="_self">
        Skip to the content
      </a>
      <aside class={["side", { open: open() }]}>
        <div class="side-head">
          <a class="brand" href={project() ? `/p/${project()?.slug}` : "/"}>
            <Show when={project()} fallback={<><Mark />duckfunnel</>}>
              {current => (
                <>
                  <ProjectMark logo={current().logo} />
                  <span>{current().name}</span>
                </>
              )}
            </Show>
          </a>
          <button
            type="button"
            class="button menu"
            aria-expanded={open() ? "true" : "false"}
            onClick={() => setOpen(!open())}
          >
            Menu
          </button>
        </div>
        <nav aria-label="Pages" onClick={() => setOpen(false)}>
          <Show when={props.projects.length > 1}>
            <label class="filter">
              Project
              <select
                value={project()?.slug ?? ""}
                onClick={event => event.stopPropagation()}
                onChange={event => go(href(`/p/${event.currentTarget.value}`))}
              >
                <For each={props.projects}>
                  {each => <option value={each.slug}>{each.name}</option>}
                </For>
              </select>
            </label>
          </Show>
          <Show when={project()}>
            {current => (
              <ul>
                <For each={PAGES}>
                  {([path, name]) => (
                    <li>
                      <a
                        href={href(
                          path
                            ? `/p/${current().slug}/${path}`
                            : `/p/${current().slug}`,
                        )}
                        aria-current={
                          !inAccount() &&
                          (page() === path ||
                            (page() === "people" && path === "events"))
                            ? "page"
                            : undefined
                        }
                      >
                        {name}
                      </a>
                    </li>
                  )}
                </For>
              </ul>
            )}
          </Show>
          <ul class="side-foot">
            <li>
              <a href="/account" aria-current={inAccount() ? "page" : undefined}>
                {props.user}
              </a>
            </li>
            <li>
              <button type="button" class="link" onClick={leave}>
                Sign out
              </button>
            </li>
            <li class="made-with">
              <Mark />
              duckfunnel
            </li>
          </ul>
        </nav>
      </aside>
      <main id="content" tabindex="-1">
        <Show
          when={!inAccount()}
          fallback={<AccountPage user={props.user} />}
        >
          <Show
            when={project()}
            fallback={
              <Empty title="There is no such project here">
                Ask its owner for an invite.
              </Empty>
            }
          >
            {current => (
              <ProjectPage
                project={current()}
                page={page()}
                rest={props.segments.slice(3)}
                onChanged={props.state.reload}
              />
            )}
          </Show>
        </Show>
      </main>
    </div>
  )
}

/** A page of a project, with what its funnels are. */
function ProjectPage(props: {
  project: Project
  page: string
  rest: string[]
  onChanged: () => void
}): JSX.Element {
  const slug = () => props.project.slug
  const changes = () => CHANGES.includes(props.project.role)
  const config = createMemo(() => get<Config>(`/api/projects/${slug()}/config`))
  return (
    <Switch
      fallback={
        <Empty title="There is no such page">
          Pick one on the side.
        </Empty>
      }
    >
      <Match when={props.page === ""}>
        <OverviewPage slug={slug()} />
      </Match>
      <Match when={props.page === "funnel"}>
        <Report data={config}>
          {read => <FunnelPage slug={slug()} config={read()} />}
        </Report>
      </Match>
      <Match when={props.page === "attribution"}>
        <Report data={config}>
          {read => <AttributionPage slug={slug()} config={read()} />}
        </Report>
      </Match>
      <Match when={props.page === "active"}>
        <ActivePage slug={slug()} />
      </Match>
      <Match when={props.page === "retention"}>
        <RetentionPage slug={slug()} />
      </Match>
      <Match when={props.page === "events"}>
        <EventsPage slug={slug()} />
      </Match>
      <Match when={props.page === "people" && props.rest[0]}>
        {id => <PersonPage slug={slug()} id={id()} canHide={changes()} />}
      </Match>
      <Match when={props.page === "settings"}>
        <SettingsPage
          project={props.project}
          config={config}
          onChanged={props.onChanged}
        />
      </Match>
    </Switch>
  )
}
