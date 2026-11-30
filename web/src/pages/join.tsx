import { createMemo, createSignal, Show } from "solid-js"
import { get, type Link, post } from "../api.ts"
import { makePasskey } from "../passkey.ts"
import { go } from "../router.ts"
import { Act, Mark, Report } from "../ui.tsx"

/** Where an invite or a sign-in link leads. */
export function JoinPage(props: { token: string; onJoined: () => void }) {
  const link = createMemo(() =>
    get<Link>(`/api/links/${encodeURIComponent(props.token)}`),
  )
  const [name, setName] = createSignal("")
  function enter() {
    go("/", true)
    props.onJoined()
  }
  async function make() {
    await makePasskey(props.token, name())
    enter()
  }
  async function join() {
    await post(`/api/links/${encodeURIComponent(props.token)}/join`)
    enter()
  }
  return (
    <main class="door">
      <Mark />
      <Report data={link}>
        {read => (
          <Show
            when={read().kind === "invite"}
            fallback={
              <>
                <h1>Welcome back, {read().user}</h1>
                <p>
                  Make a new passkey on this device. It is how you sign in from
                  now on; your other passkeys keep working.
                </p>
                <Act run={make} kind="primary">
                  Make a passkey
                </Act>
              </>
            }
          >
            <h1>Join {read().project}</h1>
            <p>
              You are invited as {read().role === "viewer" ? "a" : "an"}{" "}
              {read().role}.
            </p>
            <Show
              when={read().signedInAs}
              fallback={
                <>
                  <label class="field">
                    Your name
                    <input
                      type="text"
                      autocomplete="name"
                      maxlength="60"
                      value={name()}
                      onInput={event => setName(event.currentTarget.value)}
                    />
                  </label>
                  <Act run={make} kind="primary" disabled={!name().trim()}>
                    Join with a passkey
                  </Act>
                  <p class="hint">
                    A passkey is your fingerprint, face or device lock, kept by
                    your phone, computer or password manager. There is no
                    password to make up.
                  </p>
                </>
              }
            >
              {signedInAs => (
                <Act run={join} kind="primary">
                  Join as {signedInAs()}
                </Act>
              )}
            </Show>
          </Show>
        )}
      </Report>
    </main>
  )
}
