# Change: Recover a dedicated workbench before submitting a task

## Why

A retained container can be mistaken for a running Worker. An obsolete offline launcher can select incompatible images. The VM can finish booting after the client times out and leave no usable context. Retrying the entire launch risks submitting a second task.

## What Changes

- Add an opt-in Python API for trusted operator launchers. Keep the two-phase diagnostic CLI read-only.
- Verify inactive history, select one complete release and recover a missing context in a private configuration. Recheck before use.
- Check an empty deployment and resolve an uncertain create response using only the original receipt.

## Impact

- Affected spec: repository-coding.
- Affected code: host scripts, synthetic tests and the subscription runbook. No changes to Gateway, capacity, migrations, deployment defaults or Worker access.
