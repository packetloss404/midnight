import vinext from "vinext";
import { defineConfig } from "vite";

const publicHeaders = [
  {
    key: "Content-Security-Policy",
    value: "default-src 'self'; base-uri 'self'; connect-src 'self'; font-src 'self'; form-action 'self' https://github.com; frame-ancestors 'none'; img-src 'self' data:; object-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; upgrade-insecure-requests",
  },
  { key: "Permissions-Policy", value: "camera=(), geolocation=(), microphone=()" },
  { key: "Referrer-Policy", value: "strict-origin-when-cross-origin" },
  { key: "Strict-Transport-Security", value: "max-age=31536000; includeSubDomains" },
  { key: "X-Content-Type-Options", value: "nosniff" },
  { key: "X-Frame-Options", value: "DENY" },
];

export function publicSiteConfig(assetPrefix = "") {
  const usePolling = process.env.CODEX_SANDBOX === "seatbelt";

  return defineConfig({
    server: usePolling ? { watch: { useFsEvents: false, usePolling: true } } : undefined,
    plugins: [
      vinext({
        nextConfig: {
          assetPrefix,
          async headers() {
            return [{ source: "/:path*", headers: publicHeaders }];
          },
        },
      }),
    ],
  });
}
