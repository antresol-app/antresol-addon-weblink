import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vitest/config'

// The tests need no core checkout: the SDK is src/test/sdk.tsx.
export default defineConfig({
  resolve: {
    alias: [{ find: /^@antresol\/addon-sdk$/, replacement: fileURLToPath(new URL('./src/test/sdk.tsx', import.meta.url)) }],
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/__tests__/**/*.test.tsx'],
    css: { modules: { classNameStrategy: 'non-scoped' } },
  },
})
