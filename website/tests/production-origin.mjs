import { get } from "node:http";
import { fileURLToPath } from "node:url";
import { startProdServer } from "vinext/server/prod-server";

export async function productionOrigin(target) {
  const outDir = fileURLToPath(new URL(`../apps/${target}/dist`, import.meta.url));
  const { server, port } = await startProdServer({
    host: "127.0.0.1",
    port: 0,
    outDir,
    silent: true,
  });

  const origin = `http://127.0.0.1:${port}`;
  return {
    origin,
    fetchPage(path = "/") {
      return fetch(origin + path, { headers: { accept: "text/html" } });
    },
    redirectFor(path, host) {
      return new Promise((resolve, reject) => {
        get(origin + path, { headers: { host } }, (response) => {
          const { statusCode, headers } = response;
          response.resume();
          resolve({ status: statusCode, location: headers.location });
        }).on("error", reject);
      });
    },
    close() {
      return new Promise((resolve, reject) => {
        server.close((error) => error ? reject(error) : resolve());
        server.closeAllConnections();
      });
    },
  };
}
