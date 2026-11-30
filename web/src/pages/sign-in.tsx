import { createSignal, Show } from "solid-js"
import { post, sentence } from "../api.ts"
import { signIn } from "../passkey.ts"
import { Act, Mark } from "../ui.tsx"

export function SignInPage(props: {
  passkeys: boolean
  onSignedIn: () => void
}) {
  const [busy, setBusy] = createSignal(false)
  const [failed, setFailed] = createSignal("")
  async function enter(event: SubmitEvent) {
    event.preventDefault()
    // Read from the form: a password manager may fill it without a word.
    const form = new FormData(event.target as HTMLFormElement)
    setBusy(true)
    setFailed("")
    try {
      await post("/api/sign-in/key", {
        name: form.get("username"),
        key: form.get("password"),
      })
      // A page load after the form is how a password manager knows to save it.
      location.reload()
    } catch (error) {
      setFailed(sentence(error))
      setBusy(false)
    }
  }
  async function usePasskey() {
    await signIn()
    props.onSignedIn()
  }
  return (
    <main class="door">
      <Mark />
      <h1>duckfunnel</h1>
      <form class="door-form" method="post" onSubmit={enter}>
        <label class="field">
          Name
          <input
            type="text"
            name="username"
            autocomplete="username"
            autocapitalize="none"
            spellcheck="false"
            maxlength="60"
            required
          />
        </label>
        <label class="field">
          Key
          <input
            type="password"
            name="password"
            autocomplete="current-password"
            required
          />
        </label>
        <button
          type="submit"
          class="button primary"
          disabled={busy()}
          aria-busy={busy() ? "true" : "false"}
        >
          Sign in
        </button>
        <Show when={failed()}>
          <span class="failed" role="alert">
            {failed()}
          </span>
        </Show>
      </form>
      <Show when={props.passkeys}>
        <Act run={usePasskey}>Sign in with a passkey</Act>
      </Show>
    </main>
  )
}
