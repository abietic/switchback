"use strict";

// codex-acp 1.1.2 disposes its internal RPC connection on child exit, but
// may leave the ACP prompt pending. Propagate that loss as EOF to the shim.
// This preload runs only in the trusted ACP process, never in its tools.
const { subscribe } = require("node:diagnostics_channel");
const codex = process.env.CODEX_PATH;

subscribe("child_process", ({ process: child }) => {
  child.once("spawn", () => {
    if (child.spawnfile !== codex || child.spawnargs.length !== 2 || child.spawnargs[1] !== "app-server") return;
    child.prependOnceListener("exit", () => {
      if (!child.killed && !process.stdin.destroyed && !process.stdin.readableEnded) process.exit(1);
    });
  });
});
