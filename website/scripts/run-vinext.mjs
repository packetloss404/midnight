import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";

const [target, command, ...args] = process.argv.slice(2);
if (!["site", "docs"].includes(target) || !["dev", "build", "start"].includes(command)) {
  console.error("Usage: node scripts/run-vinext.mjs <site|docs> <dev|build|start>");
  process.exit(1);
}

const app = fileURLToPath(new URL(`../apps/${target}/`, import.meta.url));
const cli = fileURLToPath(new URL("../node_modules/vinext/dist/cli.js", import.meta.url));
const child = spawn(process.execPath, [cli, command, ...args], {
  cwd: app,
  stdio: "inherit",
});

child.on("error", (error) => {
  console.error(`Could not start vinext: ${error.message}`);
  process.exitCode = 1;
});

child.on("exit", (code, signal) => {
  if (signal) {
    console.error(`vinext stopped after signal ${signal}`);
    process.exitCode = 1;
  } else {
    process.exitCode = code ?? 1;
  }
});
