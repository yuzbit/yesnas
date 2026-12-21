import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss()],
  // in development, pass API calls to the running backend
  server: { proxy: { '/api': 'http://127.0.0.1:8088' } },
  // the app, and the page a file is printed from
  build: { rollupOptions: { input: { main: 'index.html', print: 'print.html' } } },
})
