// Sends events to the duckfunnel server at the address given, as the server
// client whose ID and secret follow: what the server's own tests run to see a
// JavaScript backend's events arrive. It does what sdk/go/example does, and
// prints the same three lines of JSON.
import { duckfunnel, isRefusal, type Result } from "../src/index.ts"

const [origin = "", id = "", secret = ""] = process.argv.slice(2)
const client = duckfunnel({ origin, client: { id, secret }, atOnce: 2 })
const signal = AbortSignal.timeout(5000)
const joined = Date.UTC(2025, 2, 3, 10)

const sent = await client.send(
  [
    { id: "signed_up:a1", name: "signed_up", time: new Date(joined), account: "a1", install: "browser-1" },
    { id: "bad:a1", name: "Not snake case", account: "a1" },
    {
      id: "paid:in_1", name: "paid", time: new Date(joined + 3_600_000), account: "a1", amount: 1900, currency: "usd",
      os: "windows", app_version: "1.4.2",
    },
    { id: "signed_up:a1", name: "signed_up", time: new Date(joined), account: "a1" },
  ],
  { signal },
)
console.log(JSON.stringify([sent]))

const reported: Result[] = []
const queue = client.queue({
  everyMs: 3_600_000,
  report(result, error) {
    if (error) throw error
    reported.push(result)
  },
})
for (const event of ["show_created:s1", "show_created:s2", "Bad:s3"]) {
  queue.track({ id: event, name: event.slice(0, event.indexOf(":")), account: "a1" })
}
await queue.close({ signal })
console.log(JSON.stringify(reported))

const chrome =
  "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
await client.here({ account: "a1", user_agent: chrome }, { signal })
await client.send([{ id: "signed_up:a2", name: "signed_up", account: "a2" }], { signal })
await client.forget({ account: "a2" }, { signal })
try {
  await client.forget({ account: "a1", install: "browser-1" }, { signal })
} catch (error) {
  if (!isRefusal(error)) throw error
  console.log(JSON.stringify({ status: error.status, reason: error.reason }))
}
