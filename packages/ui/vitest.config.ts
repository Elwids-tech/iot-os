import { defineConfig } from "vitest/config"

// forge.test.ts reads the colours out of tokens.css; Vitest leaves CSS files empty otherwise.
export default defineConfig({ test: { css: { include: /tokens\.css/ } } })
