import { createEffect, createMemo } from "solid-js"
import { type AuthorizationRequest, get, post } from "../api.ts"
import { url } from "../router.ts"
import { Act, Mark, Report } from "../ui.tsx"

/** Asks whether a program, such as an MCP client, may read reports. */
export function AuthorizePage() {
  const request = createMemo(() =>
    get<AuthorizationRequest>(`/api/oauth/request${url().search}`),
  )
  async function decide(allow: boolean) {
    const answer = await post<{ url: string }>("/api/oauth/approve", {
      query: url().search.slice(1),
      allow,
    })
    location.assign(answer.url)
  }
  return (
    <main class="door">
      <Mark />
      <Report data={request}>
        {read => (
          <>
            <Titled title={read().title} />
            <h1>
              Let {read().program} read {read().title}?
            </h1>
            <p>
              It will see the reports and the events of {read().project}, as you
              can. It cannot change anything.
            </p>
            <p>
              You go back to <strong>{read().host}</strong> either way. Say no if
              you did not just start this yourself.
            </p>
            <p class="row">
              <Act run={() => decide(true)} kind="primary">
                Allow
              </Act>
              <Act run={() => decide(false)}>No</Act>
            </p>
          </>
        )}
      </Report>
    </main>
  )
}

/** Names the tab after what the program asks to read. */
function Titled(props: { title: string }) {
  createEffect(
    () => props.title,
    title => {
      document.title = title
    },
  )
  return null
}
