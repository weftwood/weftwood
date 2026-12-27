// Runs test/editor.js in a fresh VS Code. WEFT_BIN is the weft command to use.
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { runTests } from "@vscode/test-electron";

const here = (name) => fileURLToPath(new URL(name, import.meta.url));
const profile = mkdtempSync(path.join(tmpdir(), "weft-vscode-"));
mkdirSync(path.join(profile, "User"));
writeFileSync(path.join(profile, "User/settings.json"), JSON.stringify({ "weft.path": process.env.WEFT_BIN ?? "" }));
try {
  await runTests({
    version: process.env.VSCODE_VERSION ?? "stable",
    extensionDevelopmentPath: here(".."),
    extensionTestsPath: here("./editor.js"),
    launchArgs: [here("../../../examples/stream"), "--disable-extensions", "--disable-workspace-trust", "--user-data-dir", profile],
  });
} finally {
  rmSync(profile, { recursive: true, force: true });
}
