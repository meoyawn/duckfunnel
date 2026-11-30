import { signIn } from "../passkey.ts"
import { Act, Mark } from "../ui.tsx"

export function SignInPage(props: { onSignedIn: () => void }) {
  async function enter() {
    await signIn()
    props.onSignedIn()
  }
  return (
    <main class="door">
      <Mark />
      <h1>duckfunnel</h1>
      <p>Sign in with the passkey you made when you joined.</p>
      <Act run={enter} kind="primary">
        Sign in with a passkey
      </Act>
      <p class="hint">
        No passkey on this device? Use your phone when the browser asks, or ask
        an owner of your project for a sign-in link.
      </p>
    </main>
  )
}
