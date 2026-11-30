import solid from "@solidjs/vite-plugin"
import { defineConfig } from "vite"

const server = "http://localhost:8790"

export default defineConfig({
  plugins: [solid()],
  // Everything but the dashboard itself is the binary's.
  server: { proxy: { "/api": server, "/mcp": server, "/.well-known": server } },
})
