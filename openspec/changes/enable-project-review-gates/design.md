## Context

Different projects use different languages and integration environments. The application already owns snapshots, Task revision checks and authorization. The operator owns build tools and test data.

## Decisions

- Keep the catalog outside candidate repositories. Each named registration binds a full commit, exact source digest, verifier path and digest, required checks and request budget. New revisions use new registrations. A single project selection supplies the deployment snapshot and review policy. Never switch a running deployment to a different snapshot.
- The trusted transport resolves one existing, manual Task. An unprivileged Worker requests a source check over its own mailbox. No host executable, socket, arbitrary test command or account volume is granted to the Worker.
- The verifier must isolate candidate execution and return bounded diagnostics safe for Worker consumption. Check executability, path integrity and digest before and after checks. A successful preview cannot approve a delivery.
- Check the Task, Session, Run, patch and source at handoff. Write and sync one intent before requesting Rework. An ambiguous acknowledgement requires reconciliation. The gate never sends Accept.

## Risks and recovery

An operator program is trusted code. Pinning its entry point does not secure arbitrary dependencies. Keep its environment separately managed. The catalog is private and intended for a single operator. Do not export the catalog to the Worker or the public repository. An incompatible result stops the gate. Keep the output directory for inspection. Opting out leaves the original manual delivery path available.
