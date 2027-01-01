// Runs VS Code's tokenizer over every .weft file of the repository.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const oniguruma = require("vscode-oniguruma");
const textmate = require("vscode-textmate");
const repository = fileURLToPath(new URL("../../..", import.meta.url));

await oniguruma.loadWASM(readFileSync(require.resolve("vscode-oniguruma/release/onig.wasm")));
const registry = new textmate.Registry({
  onigLib: Promise.resolve({
    createOnigScanner: (patterns) => new oniguruma.OnigScanner(patterns),
    createOnigString: (text) => new oniguruma.OnigString(text),
  }),
  // VS Code brings the grammars of the other languages.
  loadGrammar: async (scopeName) => scopeName === "source.weft"
    ? textmate.parseRawGrammar(readFileSync(new URL("../syntaxes/weft.tmLanguage.json", import.meta.url), "utf8"), "weft.json")
    : { scopeName, patterns: [], repository: {} },
});
const grammar = await registry.loadGrammar("source.weft");

function tokenize(source) {
  let stack = textmate.INITIAL;
  const tokens = [];
  source.split("\n").forEach((text, line) => {
    const result = grammar.tokenizeLine(text, stack);
    stack = result.ruleStack;
    for (const t of result.tokens) tokens.push({ line: line + 1, text: text.slice(t.startIndex, t.endIndex), scopes: t.scopes.join(" ") });
  });
  return { tokens, depth: stack.depth };
}

const scopeOf = (tokens, text, nth = 0) => tokens.filter((t) => t.text.trim() === text)[nth]?.scopes ?? "(no such token)";

const files = execFileSync("git", ["ls-files", "-z", "*.weft"], { cwd: repository, encoding: "utf8" }).split("\0").filter(Boolean);

test("every .weft file ends outside all constructs", () => {
  assert.ok(files.length > 30);
  for (const file of files) {
    const source = readFileSync(`${repository}/${file}`, "utf8");
    const { tokens, depth } = tokenize(source);
    assert.equal(depth, 1, `${file} leaves a construct open`);
    const declared = [...source.matchAll(/^(?:island )?component (\w+)/gm)].map((m) => m[1]);
    const found = tokens.filter((t) => t.scopes.includes("entity.name.function.component")).map((t) => t.text);
    assert.deepEqual(found, declared, file);
  }
});

test("names, expressions and scripts have their own scopes", () => {
  const { tokens } = tokenize(`package app

island component Counter(props CounterProps) {
    state count = props.Start
    <script lang="ts">
      const big = (n: number) => { return n > 1 }
    </script>
    <section class="a {b}" on:click={inc} hidden>
        Count if you like: {count} &amp; <ui.Card Title={"}"} />
        if count > 9 {
            <p>{count}</p>
        } else {
            text
        }
        for _, t := range props.Tasks key={t.ID} {
            <li>{t.Title}</li>
        }
        live bid := props.Bid {
            <b>{bid.Amount}</b>
        }
    </section>
}

func after() {}
`);
  const is = (text, scope, nth) => assert.match(scopeOf(tokens, text, nth), new RegExp(scope.replaceAll(".", "\\.")), text);
  is("island", "storage.modifier.weft");
  is("Counter", "entity.name.function.component");
  is("CounterProps", "entity.name.type");
  is("state", "storage.type.state");
  is("const big = (n: number) => { return n > 1 }", "source.ts");
  is("section", "entity.name.tag");
  is("class", "entity.other.attribute-name");
  is("a {b}", "string.quoted.double.html");
  is("on:click", "directive.weft");
  is("inc", "meta.embedded.line.go");
  is("ui.Card", "support.class.component");
  is("if", "keyword.control.weft");
  is("else", "keyword.control.weft");
  is("for", "keyword.control.weft");
  is("key", "keyword.control.weft");
  is("live", "keyword.control.weft");
  is("range", "keyword.control.go");
  assert.doesNotMatch(scopeOf(tokens, "Count if you like:"), /keyword|embedded/);
  assert.doesNotMatch(scopeOf(tokens, "func after() {}"), /html/);
});

test("a data attribute without a value looks like one with a value", () => {
  const { tokens } = tokenize(`package app

component Page() {
    <span data-picked>a</span>
    <input data-last/>
    <p data-full="x">b</p>
}`);
  const full = scopeOf(tokens, "data-full");
  assert.match(full, /entity\.other\.attribute-name\.html/);
  assert.equal(scopeOf(tokens, "data-picked"), full);
  assert.equal(scopeOf(tokens, "data-last"), full);
});
