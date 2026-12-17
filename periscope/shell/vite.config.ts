// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// Dev proxy: /api (backend API) and /plugins (embedded-tool proxy) go to
// the Go server — the browser only ever talks to the shell origin.
export default defineConfig({
  plugins: [react()],
  server: {
    proxy: {
      '/api': 'http://localhost:8080',
      '/plugins': 'http://localhost:8080',
    },
  },
})
