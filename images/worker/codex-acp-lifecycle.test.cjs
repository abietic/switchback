"use strict";

const assert = require("node:assert/strict");
const { spawnSync } = require("node:child_process");
const path = require("node:path");
const test = require("node:test");

// The stand-in stays alive after its child exits unless the preload closes it.
function probe(executable, args) {
  const lifecycle = path.join(__dirname, "codex-acp-lifecycle.cjs");
  const program = `
    const { spawn } = require("node:child_process");
    const child = spawn(process.argv[1], process.argv.slice(2));
    child.on("exit", () => process.exit(0));
  `;
  const result = spawnSync(process.execPath, ["--require", lifecycle, "-e", program, executable, ...args], {
    env: { CODEX_PATH: "/usr/bin/false" },
    timeout: 5000,
  });
  assert.ifError(result.error);
  assert.equal(result.stderr.toString(), "");
  assert.equal(result.stdout.toString(), "");
  return result.status;
}

test("an unexpected app-server exit closes ACP", () => {
  assert.equal(probe("/usr/bin/false", ["app-server"]), 1);
});

test("other subprocesses and commands do not close ACP", () => {
  assert.equal(probe("/usr/bin/true", ["app-server"]), 0);
  assert.equal(probe("/usr/bin/false", ["--version"]), 0);
  assert.equal(probe("/usr/bin/false", ["app-server", "other"]), 0);
});
