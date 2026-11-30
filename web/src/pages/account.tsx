import { createMemo, createSignal, For, refresh, Show } from "solid-js"
import { get, post, remove, type Token } from "../api.ts"
import { when } from "../format.ts"
import { go } from "../router.ts"
import { Act, Copyable, Notice, Report } from "../ui.tsx"

export function AccountPage(props: { user: string }) {
  const tokens = createMemo(() => get<Token[]>("/api/tokens"))
  const [name, setName] = createSignal("")
  const [made, setMade] = createSignal("")
  async function make() {
    const { token } = await post<{ token: string }>("/api/tokens", {
      name: name(),
    })
    setMade(token)
    setName("")
    refresh(tokens)
  }
  async function addPasskey() {
    const { url } = await post<{ url: string }>("/api/passkeys")
    go(new URL(url).pathname)
  }
  async function revoke(id: string) {
    await remove(`/api/tokens/${id}`)
    refresh(tokens)
  }
  return (
    <>
      <header class="page-head">
        <h1>{props.user}</h1>
      </header>
      <section>
        <h2>Passkey</h2>
        <p>
          Sign in with your fingerprint, face or device lock, kept by your phone,
          computer or password manager.
        </p>
        <Act run={addPasskey}>Add a passkey</Act>
      </section>
      <section>
        <h2>Ask an AI agent</h2>
        <p>
          Agents read the reports over MCP, and run read-only SQL on a copy of
          the events. They sign in through this site, as you.
        </p>
        <Copyable text={`${location.origin}/mcp`} label="the MCP address" />
        <p>For Claude Code:</p>
        <Copyable
          text={`claude mcp add --transport http duckfunnel ${location.origin}/mcp`}
          label="the command"
        />
      </section>
      <section>
        <h2>Programs and tokens</h2>
        <Report data={tokens}>
          {read => (
            <Show
              when={read().length > 0}
              fallback={<p class="hint">Nothing can read your reports yet.</p>}
            >
              <div class="scroll">
                <table>
                  <thead>
                    <tr>
                      <th>Name</th>
                      <th>Kind</th>
                      <th>Made</th>
                      <th>Last used</th>
                      <th>Ends</th>
                      <th>
                        <span class="visually-hidden">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    <For each={read()}>
                      {each => (
                        <tr>
                          <th scope="row">{each.name}</th>
                          <td>{each.program ? "signed in" : "token"}</td>
                          <td>{when(each.created)}</td>
                          <td>{each.used ? when(each.used) : "never"}</td>
                          <td>{when(each.expires)}</td>
                          <td class="n">
                            <Act
                              run={() => revoke(each.id)}
                              kind="danger"
                              confirm={`Stop ${each.name} from reading your reports?`}
                            >
                              Remove
                            </Act>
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
          <Notice kind="info">
            <p>Copy the token now: it is not shown again.</p>
            <Copyable text={made()} label="the token" />
          </Notice>
        </Show>
        <div class="row end">
          <label class="field">
            A token for something that cannot sign in
            <input
              type="text"
              placeholder="What will use it"
              maxlength="60"
              value={name()}
              onInput={event => setName(event.currentTarget.value)}
            />
          </label>
          <Act run={make} disabled={!name().trim()}>
            Make a token
          </Act>
        </div>
      </section>
    </>
  )
}
