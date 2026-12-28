/// <reference types="vitest/config" />
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
  plugins: [react()],
  // Read VITE_* variables from the repository root .env (the same file the services use).
  // Vite exposes ONLY variables with the VITE_ prefix to the browser; ADMIN_KEY and the
  // database passwords in the same file never reach the bundle.
  envDir: "../..",
  server: { port: 5173, strictPort: true }, // the CORS allow-list names this exact origin
  test: { environment: "node", include: ["src/**/*.test.ts"] },
});