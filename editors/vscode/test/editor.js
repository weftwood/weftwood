// Runs inside VS Code, with examples/stream open.
const assert = require("node:assert/strict");
const vscode = require("vscode");

async function until(what, check) {
  let last;
  for (let i = 0; i < 600; i++) {
    last = await check();
    if (last) return last;
    await new Promise((done) => setTimeout(done, 100));
  }
  assert.fail(`timed out waiting for ${what}`);
}

exports.run = async () => {
  const [file] = await vscode.workspace.findFiles("app/page.weft");
  const document = await vscode.workspace.openTextDocument(file);
  const editor = await vscode.window.showTextDocument(document);
  assert.equal(document.languageId, "weft");
  const at = (text, inside = 1) => document.positionAt(document.getText().indexOf(text) + inside);
  const ask = (command, position, ...rest) => vscode.commands.executeCommand(command, file, position, ...rest);

  const hover = await until("a hover", async () => (await ask("vscode.executeHoverProvider", at("{data.Heading}", 7)))[0]);
  assert.match(hover.contents[0].value, /field Heading string/);
  assert.deepEqual(vscode.languages.getDiagnostics(file), []);

  const [target] = await ask("vscode.executeDefinitionProvider", at("{data.Heading}", 7));
  assert.equal((target.range ?? target.targetRange).start.line, at("Heading string").line);

  await editor.edit((edit) => edit.insert(at("{data.Heading}", 5), "."));
  const wanted = document.positionAt(document.getText().indexOf("{data..Heading}") + 6);
  const list = await ask("vscode.executeCompletionItemProvider", wanted, ".");
  assert.ok(list.items.some((item) => (item.label.label ?? item.label) === "Slow"), "completion offers the fields");
  const errors = await until("an error", () => {
    const found = vscode.languages.getDiagnostics(file);
    return found.length && found;
  });
  assert.equal(errors[0].range.start.line, wanted.line);

  await vscode.commands.executeCommand("undo");
  await until("the error to go away", () => vscode.languages.getDiagnostics(file).length === 0);

  const rename = () => ask("vscode.executeDocumentRenameProvider", at("Heading string"), "Headline");
  const edits = (await rename()).get(file);
  assert.equal(edits.length, document.getText().match(/\bHeading\b/g).length);
  assert.ok(edits.every((edit) => edit.newText === "Headline" && document.getText(edit.range) === "Heading"));
  const [main] = await vscode.workspace.findFiles("main.go");
  const goEditor = await vscode.window.showTextDocument(await vscode.workspace.openTextDocument(main));
  await goEditor.edit((edit) => edit.insert(new vscode.Position(0, 0), "\n"));
  await assert.rejects(rename, /Save the open Go files first/);
  await vscode.commands.executeCommand("workbench.action.files.revert");
  await vscode.window.showTextDocument(document);

  const formatted = document.getText();
  await vscode.window.activeTextEditor.edit((edit) => edit.insert(at("{data.Heading}"), "  "));
  await vscode.commands.executeCommand("editor.action.formatDocument");
  assert.equal(document.getText(), formatted);
  await vscode.commands.executeCommand("weft.restart");
  await until("a hover after a restart", async () => (await ask("vscode.executeHoverProvider", at("{data.Heading}", 7)))[0]);
};
