import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    proxy: {
      // `npm run dev` talks to a hub on localhost: the SPA calls same-origin
      // /api/... and Vite forwards it.
      '/api': 'http://127.0.0.1:8080',
    },
  },
});
