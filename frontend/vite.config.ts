import { defineConfig, loadEnv } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig(({ mode }) => {
  const { OPENFLYWHEEL_DEV_API = "http://127.0.0.1:8787" } = loadEnv(mode, ".", "OPENFLYWHEEL_DEV_");
  const proxy = { "/v1": OPENFLYWHEEL_DEV_API, "/healthz": OPENFLYWHEEL_DEV_API, "/readyz": OPENFLYWHEEL_DEV_API };
  return {
    plugins: [react()],
    server: { port: 5174, proxy },
    preview: { proxy },
    build: { outDir: "dist", emptyOutDir: true },
  };
});
