import { createMemo, createSignal, For, refresh, Show } from "solid-js"
import {
  type Client,
  type Config,
  type Funnel,
  get,
  post,
  type Project,
  put,
  remove,
  type Role,
  sentence,
  type Team,
} from "../api.ts"
import { date, when } from "../format.ts"
import { Act, Copyable, Notice, ProjectMark, Report } from "../ui.tsx"

const ROLES: Role[] = ["viewer", "admin", "owner"]

export function SettingsPage(props: {
  project: Project
  config: () => Config
  /** The project's name or logo is another now. */
  onChanged: () => void
}) {
  const path = () => `/api/projects/${props.project.slug}`
  const changes = () => props.project.role !== "viewer"
  return (
    <>
      <header class="page-head">
        <h1>Settings</h1>
      </header>
      <Show
        when={changes()}
        fallback={
          <p class="hint">
            You can read the reports. An admin can change what is here.
          </p>
        }
      >
        <Identity
          path={path()}
          project={props.project}
          onChanged={props.onChanged}
        />
        <Clients path={path()} />
      </Show>
      <TeamSection path={path()} role={props.project.role} />
      <Show when={changes()}>
        <Report data={props.config}>
          {config => <Meaning path={path()} config={config()} />}
        </Report>
        <NewProject />
      </Show>
    </>
  )
}

/** What the project is called here, and its picture. */
function Identity(props: {
  path: string
  project: Project
  onChanged: () => void
}) {
  const [name, setName] = createSignal(props.project.name)
  const [failed, setFailed] = createSignal("")
  async function rename() {
    await put(props.path, { name: name() })
    props.onChanged()
  }
  async function choose(input: HTMLInputElement) {
    const file = input.files?.[0]
    // The same file can be chosen again once it is better.
    input.value = ""
    if (!file) return
    setFailed("")
    try {
      await put(`${props.path}/logo`, { svg: await file.text() })
      props.onChanged()
    } catch (error) {
      setFailed(sentence(error))
    }
  }
  async function removeLogo() {
    await remove(`${props.path}/logo`)
    props.onChanged()
  }
  return (
    <section>
      <h2>Project</h2>
      <div class="identity">
        <div class="identity-logo">
          <ProjectMark logo={props.project.logo} />
        </div>
        <div>
          <div class="row">
            <label class="button">
              {props.project.logo ? "Replace the logo" : "Choose a logo"}
              <input
                type="file"
                class="visually-hidden"
                accept="image/svg+xml,.svg"
                aria-describedby="logo-hint"
                onChange={event => choose(event.currentTarget)}
              />
            </label>
            <Show when={props.project.logo}>
              <Act run={removeLogo} kind="danger">
                Remove
              </Act>
            </Show>
          </div>
          <p class="hint" id="logo-hint">
            An SVG, square, up to 48 KB.
          </p>
          <Show when={failed()}>
            <span class="failed" role="alert">
              {failed()}
            </span>
          </Show>
        </div>
      </div>
      <div class="row end">
        <label class="field">
          Name
          <input
            type="text"
            maxlength="60"
            value={name()}
            onInput={event => setName(event.currentTarget.value)}
          />
        </label>
        <Act
          run={rename}
          disabled={!name().trim() || name().trim() === props.project.name}
        >
          Save
        </Act>
      </div>
    </section>
  )
}

const words = (text: string) => text.split(/[\s,]+/).filter(Boolean)

function Clients(props: { path: string }) {
  const clients = createMemo(() => get<Client[]>(`${props.path}/clients`))
  const [name, setName] = createSignal("")
  const [kind, setKind] = createSignal<Client["kind"]>("server")
  const [events, setEvents] = createSignal("")
  const [made, setMade] = createSignal<{ id: string; secret: string } | null>(
    null,
  )
  async function make() {
    setMade(
      await post<{ id: string; secret: string }>(`${props.path}/clients`, {
        name: name(),
        kind: kind(),
        events: words(events()),
      }),
    )
    setName("")
    setEvents("")
    refresh(clients)
  }
  async function rotate(id: string) {
    setMade(
      await post<{ id: string; secret: string }>(
        `${props.path}/clients/${id}/rotate`,
      ),
    )
    refresh(clients)
  }
  async function revoke(id: string) {
    await remove(`${props.path}/clients/${id}`)
    refresh(clients)
  }
  return (
    <section>
      <div class="section-head">
        <h2>Clients</h2>
        <a href="/openapi.yaml" target="_blank">
          OpenAPI
        </a>
      </div>
      <p>
        Each part of the product that sends events has an ID and a secret of its
        own. All of them fill one funnel.
      </p>
      <Report data={clients}>
        {read => (
          <Show when={read().length > 0}>
            <div class="scroll">
              <table>
                <thead>
                  <tr>
                    <th>Client</th>
                    <th>Kind</th>
                    <th>Last event</th>
                    <th>
                      <span class="visually-hidden">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  <For each={read()}>
                    {each => (
                      <tr>
                        <th scope="row">
                          {each.name}
                          <div class="sub">
                            <code>{each.id}</code>
                          </div>
                        </th>
                        <td>
                          {each.revoked
                            ? "stopped"
                            : each.kind === "public"
                              ? "public"
                              : "server"}
                          <Show when={each.kind === "public"}>
                            <AllowedEvents path={props.path} client={each} />
                          </Show>
                        </td>
                        <td>{each.used ? when(each.used) : "none yet"}</td>
                        <td class="n">
                          <div class="row">
                            <Act
                              run={() => rotate(each.id)}
                              confirm={`Make a new secret for ${each.name}? The one it uses now stops working at once.`}
                            >
                              New secret
                            </Act>
                            <Show when={!each.revoked}>
                              <Act
                                run={() => revoke(each.id)}
                                kind="danger"
                                confirm={`Stop taking events from ${each.name}? What it sent stays.`}
                              >
                                Stop
                              </Act>
                            </Show>
                          </div>
                        </td>
                      </tr>
                    )}
                  </For>
                </tbody>
              </table>
            </div>
          </Show>
        )}
      </Report>
      <Show when={made()}>
        {secret => (
          <Notice kind="info">
            <p>Copy the secret now: it is not shown again.</p>
            <Copyable text={secret().id} label="the client ID" />
            <Copyable text={secret().secret} label="the client secret" />
          </Notice>
        )}
      </Show>
      <div class="row end">
        <label class="field">
          New client
          <input
            type="text"
            placeholder="web, backend, app…"
            maxlength="32"
            value={name()}
            onInput={event => setName(event.currentTarget.value)}
          />
        </label>
        <label class="field">
          Kind
          <select
            value={kind()}
            onChange={event =>
              setKind(event.currentTarget.value === "public" ? "public" : "server")
            }
          >
            <option value="server">Server: keeps its secret</option>
            <option value="public">Public: ships in an app</option>
          </select>
        </label>
        <Show when={kind() === "public"}>
          <label class="field grow">
            Events it may send
            <input
              type="text"
              placeholder="app_opened, played"
              value={events()}
              onInput={event => setEvents(event.currentTarget.value)}
            />
          </label>
        </Show>
        <Act run={make} disabled={!name().trim()}>
          Make a client
        </Act>
      </div>
    </section>
  )
}

function AllowedEvents(props: { path: string; client: Client }) {
  const [text, setText] = createSignal(props.client.events.join(", "))
  return (
    <details class="edit">
      <summary>{props.client.events.join(", ")}</summary>
      <div class="row">
        <input
          type="text"
          aria-label={`Events ${props.client.name} may send`}
          value={text()}
          onInput={event => setText(event.currentTarget.value)}
        />
        <Act
          run={() =>
            put(`${props.path}/clients/${props.client.id}`, {
              events: words(text()),
            })
          }
        >
          Save
        </Act>
      </div>
    </details>
  )
}

function TeamSection(props: { path: string; role: Role }) {
  const team = createMemo(() => get<Team>(`${props.path}/team`))
  const [label, setLabel] = createSignal("")
  const [role, setRole] = createSignal<Role>("viewer")
  const [link, setLink] = createSignal("")
  const changes = () => props.role !== "viewer"
  async function invite() {
    const { url } = await post<{ url: string }>(`${props.path}/invites`, {
      role: role(),
      label: label(),
    })
    setLink(url)
    setLabel("")
    refresh(team)
  }
  async function change(run: Promise<unknown>) {
    await run
    refresh(team)
  }
  async function signInLink(id: string) {
    const { url } = await post<{ url: string }>(
      `${props.path}/members/${id}/link`,
    )
    setLink(url)
  }
  return (
    <section>
      <h2>Team</h2>
      <Report data={team}>
        {read => (
          <div class="scroll">
            <table>
              <thead>
                <tr>
                  <th>Who</th>
                  <th>Role</th>
                  <th>Since</th>
                  <th>
                    <span class="visually-hidden">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                <For each={read().members}>
                  {each => (
                    <tr>
                      <th scope="row">{each.name}</th>
                      <td>
                        <Show when={props.role === "owner"} fallback={each.role}>
                          <select
                            aria-label={`Role of ${each.name}`}
                            value={each.role}
                            onChange={event =>
                              change(
                                put(`${props.path}/members/${each.id}`, {
                                  role: event.currentTarget.value,
                                }),
                              ).catch((error: Error) => {
                                alert(error.message)
                                refresh(team)
                              })
                            }
                          >
                            <For each={ROLES}>
                              {name => <option value={name}>{name}</option>}
                            </For>
                          </select>
                        </Show>
                      </td>
                      <td>{date(each.joined.slice(0, 10))}</td>
                      <td class="n">
                        <Show when={props.role === "owner"}>
                          <div class="row">
                            <Act run={() => signInLink(each.id)}>
                              Sign-in link
                            </Act>
                            <Act
                              run={() =>
                                change(remove(`${props.path}/members/${each.id}`))
                              }
                              kind="danger"
                              confirm={`Remove ${each.name} from this project?`}
                            >
                              Remove
                            </Act>
                          </div>
                        </Show>
                      </td>
                    </tr>
                  )}
                </For>
                <For each={read().invites}>
                  {each => (
                    <tr>
                      <th scope="row">
                        {each.label} <span class="unknown">invited</span>
                      </th>
                      <td>{each.role}</td>
                      <td>until {date(each.expires.slice(0, 10))}</td>
                      <td class="n">
                        <Show when={changes()}>
                          <Act
                            run={() =>
                              change(remove(`${props.path}/invites/${each.id}`))
                            }
                            kind="danger"
                          >
                            Take back
                          </Act>
                        </Show>
                      </td>
                    </tr>
                  )}
                </For>
              </tbody>
            </table>
          </div>
        )}
      </Report>
      <Show when={link()}>
        <Notice kind="info">
          <p>
            Send this link to them and nobody else. It works once, for 7 days,
            and whoever opens it first gets in.
          </p>
          <Copyable text={link()} label="the link" />
        </Notice>
      </Show>
      <Show when={changes()}>
        <div class="row end">
          <label class="field">
            Invite someone
            <input
              type="text"
              placeholder="Their name"
              maxlength="60"
              value={label()}
              onInput={event => setLabel(event.currentTarget.value)}
            />
          </label>
          <label class="field">
            As
            <select
              value={role()}
              onChange={event =>
                setRole(
                  ROLES.find(each => each === event.currentTarget.value) ??
                    "viewer",
                )
              }
            >
              <For
                each={
                  props.role === "owner"
                    ? ROLES
                    : ROLES.filter(each => each !== "owner")
                }
              >
                {name => <option value={name}>{name}</option>}
              </For>
            </select>
          </label>
          <Act run={invite} disabled={!label().trim()}>
            Make an invite link
          </Act>
        </div>
      </Show>
    </section>
  )
}

/** What counts as a visit and as being active, and what the funnels are. */
function Meaning(props: { path: string; config: Config }) {
  const [draft, setDraft] = createSignal(structuredClone(props.config))
  const [saved, setSaved] = createSignal(false)
  function change(changes: Partial<Config>) {
    setSaved(false)
    setDraft({ ...draft(), ...changes })
  }
  function changeFunnel(index: number, changes: Partial<Funnel>) {
    change({
      funnels: draft().funnels.map((each, i) =>
        i === index ? { ...each, ...changes } : each,
      ),
    })
  }
  function changeStep(
    funnel: number,
    step: number,
    changes: Partial<Funnel["steps"][number]>,
  ) {
    changeFunnel(funnel, {
      steps:
        draft().funnels[funnel]?.steps.map((each, i) =>
          i === step ? { ...each, ...changes } : each,
        ) ?? [],
    })
  }
  async function save() {
    await put(`${props.path}/config`, draft())
    setSaved(true)
  }
  return (
    <>
      <section>
        <h2>What counts</h2>
        <label class="field">
          A visit is
          <input
            type="text"
            value={draft().visitEvents.join(", ")}
            onChange={event =>
              change({ visitEvents: words(event.currentTarget.value) })
            }
          />
        </label>
        <label class="field">
          Someone is active when they
          <input
            type="text"
            value={draft().activeEvents.join(", ")}
            onChange={event =>
              change({ activeEvents: words(event.currentTarget.value) })
            }
          />
          <span class="hint">
            Event names, from any client. Pick what people come for, not merely
            opening the app.
          </span>
        </label>
      </section>
      <For each={draft().funnels.map((_, i) => i)}>
        {index => (
          <Show when={draft().funnels[index]}>
            {funnel => (
              <section>
                <h2>Funnel: {funnel().name}</h2>
                <div class="row end">
                  <label class="field">
                    Name
                    <input
                      type="text"
                      value={funnel().name}
                      onChange={event =>
                        changeFunnel(index, { name: event.currentTarget.value })
                      }
                    />
                  </label>
                  <label class="field">
                    Days to finish it
                    <input
                      type="number"
                      min="1"
                      max="365"
                      value={String(funnel().windowDays)}
                      onChange={event =>
                        changeFunnel(index, {
                          windowDays: Number(event.currentTarget.value),
                        })
                      }
                    />
                  </label>
                  <Show when={draft().funnels.length > 1}>
                    <Act
                      run={() =>
                        Promise.resolve(
                          change({
                            funnels: draft().funnels.filter(
                              (_, i) => i !== index,
                            ),
                          }),
                        )
                      }
                      kind="danger"
                    >
                      Remove funnel
                    </Act>
                  </Show>
                </div>
                <div class="scroll">
                  <table class="steps">
                    <thead>
                      <tr>
                        <th>Step</th>
                        <th>Any of these events</th>
                        <th>Only from these clients</th>
                        <th>
                          <span class="visually-hidden">Actions</span>
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      <For each={funnel().steps.map((_, i) => i)}>
                        {step => (
                          <Show when={funnel().steps[step]}>
                            {each => (
                              <tr>
                                <td>
                                  <input
                                    type="text"
                                    aria-label={`Step ${step + 1}`}
                                    value={each().label}
                                    onChange={event =>
                                      changeStep(index, step, {
                                        label: event.currentTarget.value,
                                      })
                                    }
                                  />
                                </td>
                                <td>
                                  <input
                                    type="text"
                                    aria-label={`Events of step ${step + 1}`}
                                    value={each().events.join(", ")}
                                    onChange={event =>
                                      changeStep(index, step, {
                                        events: words(event.currentTarget.value),
                                      })
                                    }
                                  />
                                </td>
                                <td>
                                  <input
                                    type="text"
                                    placeholder="any"
                                    aria-label={`Clients of step ${step + 1}`}
                                    value={each().sources?.join(", ") ?? ""}
                                    onChange={event =>
                                      changeStep(index, step, {
                                        sources: words(event.currentTarget.value),
                                      })
                                    }
                                  />
                                </td>
                                <td class="n">
                                  <button
                                    type="button"
                                    class="button"
                                    onClick={() =>
                                      changeFunnel(index, {
                                        steps: funnel().steps.filter(
                                          (_, i) => i !== step,
                                        ),
                                      })
                                    }
                                  >
                                    Remove
                                  </button>
                                </td>
                              </tr>
                            )}
                          </Show>
                        )}
                      </For>
                    </tbody>
                  </table>
                </div>
                <button
                  type="button"
                  class="button"
                  onClick={() =>
                    changeFunnel(index, {
                      steps: [...funnel().steps, { label: "", events: [] }],
                    })
                  }
                >
                  Add a step
                </button>
              </section>
            )}
          </Show>
        )}
      </For>
      <p class="row actions">
        <Act run={save} kind="primary">
          Save what counts and the funnels
        </Act>
        <button
          type="button"
          class="button"
          onClick={() =>
            change({
              funnels: [
                ...draft().funnels,
                {
                  id: crypto.randomUUID().slice(0, 8),
                  name: "New funnel",
                  windowDays: 30,
                  steps: [
                    { label: "", events: [] },
                    { label: "", events: [] },
                  ],
                },
              ],
            })
          }
        >
          Add a funnel
        </button>
        <Show when={saved()}>
          <span role="status">Saved.</span>
        </Show>
      </p>
    </>
  )
}

function NewProject() {
  const [slug, setSlug] = createSignal("")
  const [name, setName] = createSignal("")
  async function make() {
    await post("/api/projects", { slug: slug(), name: name() })
    location.assign(`/p/${slug()}/settings`)
  }
  return (
    <section>
      <h2>Another product</h2>
      <p>A project has its own database, clients, team and funnels.</p>
      <div class="row end">
        <label class="field">
          Name
          <input
            type="text"
            maxlength="60"
            value={name()}
            onInput={event => setName(event.currentTarget.value)}
          />
        </label>
        <label class="field">
          Short name, for addresses
          <input
            type="text"
            maxlength="40"
            pattern="[a-z0-9-]+"
            value={slug()}
            onInput={event => setSlug(event.currentTarget.value)}
          />
        </label>
        <Act run={make} disabled={!slug().trim() || !name().trim()}>
          Make a project
        </Act>
      </div>
    </section>
  )
}
