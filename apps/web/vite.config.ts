import { fileURLToPath } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// ADDR is where the API listens. One that listens everywhere is reached through localhost.
const addr = process.env.ADDR || "127.0.0.1:4680";
const server = `http://${addr.replace(/^(0\.0\.0\.0|\[::\])?:/, "127.0.0.1:")}`;

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) } },
  build: {
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            { name: "react", test: /node_modules\/(react|react-dom|scheduler)\// },
            { name: "tanstack", test: /node_modules\/@tanstack\// },
            { name: "radix", test: /node_modules\/(@radix-ui|radix-ui)\// },
            { name: "icons", test: /node_modules\/lucide-react\// },
          ],
        },
      },
    },
  },
  server: { port: 4681, strictPort: true, proxy: { "/api": server, "/v1": server, "/auth": server, "/install.sh": server, "/download": server } },
});
