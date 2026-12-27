// Starts weft lsp for .weft files.
const { execFile } = require("node:child_process");
const { access, constants } = require("node:fs/promises");
const path = require("node:path");
const { promisify } = require("node:util");
const vscode = require("vscode");
const { LanguageClient, TransportKind } = require("vscode-languageclient/node");

const run = promisify(execFile);
let client;

const executable = (file) => access(file, constants.X_OK).then(() => true, () => false);

async function findWeft() {
  const configured = vscode.workspace.getConfiguration("weft").get("path");
  if (configured) return configured;
  const name = process.platform === "win32" ? "weft.exe" : "weft";
  const dirs = (process.env.PATH ?? "").split(path.delimiter).filter(path.isAbsolute);
  try {
    // An editor started from the desktop often lacks go's bin directory.
    const { stdout } = await run("go", ["env", "GOBIN", "GOPATH"]);
    const [bin, gopath] = stdout.split(/\r?\n/);
    dirs.push(...(bin ? [bin] : []), ...gopath.split(path.delimiter).filter(Boolean).map((dir) => path.join(dir, "bin")));
  } catch {}
  for (const dir of dirs) {
    if (await executable(path.join(dir, name))) return path.join(dir, name);
  }
}

async function start() {
  const command = await findWeft();
  if (!command) {
    vscode.window.showErrorMessage(
      "The weft command was not found. Install it with: go install github.com/weftwood/weftwood/cmd/weft@latest, or set weft.path.");
    return;
  }
  const server = { command, args: ["lsp"], transport: TransportKind.stdio };
  client = new LanguageClient("weft", "Weftwood", server, {
    documentSelector: [{ scheme: "file", language: "weft" }],
    synchronize: { fileEvents: vscode.workspace.createFileSystemWatcher("**/{*.go,*.weft,go.mod,weft.json}") },
    middleware: {
      provideRenameEdits: (document, position, name, token, next) => {
        // The server reads Go files from the disk.
        if (vscode.workspace.textDocuments.some((file) => file.languageId === "go" && file.isDirty)) {
          throw new Error("Save the open Go files first. A rename can change them too.");
        }
        return next(document, position, name, token);
      },
    },
  });
  try {
    await client.start();
  } catch (error) {
    client = undefined;
    vscode.window.showErrorMessage(`${command} lsp did not start. It needs a weft version with the lsp command. ${error.message}`);
  }
}

exports.activate = async (context) => {
  context.subscriptions.push(vscode.commands.registerCommand("weft.restart", async () => {
    await exports.deactivate();
    await start();
  }));
  await start();
};

exports.deactivate = async () => {
  const old = client;
  client = undefined;
  await old?.stop();
};
