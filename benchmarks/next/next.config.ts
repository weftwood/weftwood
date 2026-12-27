import type { NextConfig } from "next"

// The smallest server that Next.js makes.
export default { output: "standalone", outputFileTracingRoot: import.meta.dirname, turbopack: { root: import.meta.dirname } } satisfies NextConfig
