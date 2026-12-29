import { afterEach, describe, expect, it, vi } from "vitest";
import type { WorkerDetailData } from "../api/contracts";
import { productionViews } from "../projections/productionViewRegistry";
import {
  WORKER_SESSION_ID,
  workerData,
  workerDelta,
  workerSnapshot,
} from "../projections/testdata/workerFixtures";
import { ClientViewReplica } from "./clientViewReplica";
import {
  FrontierViewController,
  type EventStream,
  type EventStreamFactory,
  type FrontierViewLifecycleState,
} from "./frontierViewController";

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

class FakeStream implements EventStream {
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  closed = false;
  private listeners = new Map<string, (event: MessageEvent<string>) => void>();

  addEventListener(type: string, listener: (event: MessageEvent<string>) => void): void {
    this.listeners.set(type, listener);
  }

  close(): void {
    this.closed = true;
  }

  emit(type: string, value: unknown, lastEventId = ""): void {
    this.listeners.get(type)?.(new MessageEvent(type, {
      data: JSON.stringify(value),
      lastEventId,
    }));
  }

  open(): void {
    this.onopen?.();
  }
}

describe("bound FrontierViewController", () => {
  it("decodes before commit, reconciles frozen client ids, and connects after the committed cursor", async () => {
    const replica = workerReplica();
    await replica.submitCommand({
      clientCommandId: "client-command-a",
      action: "steer",
      submit: async () => ({ command_id: "server-command-a" }),
      isDefinitiveFailure: () => false,
    });
    const { controller, fetcher, urls } = controllerHarness(replica, [workerSnapshot()]);

    controller.start();
    await vi.waitFor(() => expect(urls).toHaveLength(1));

    expect(fetcher.mock.calls[0]?.[0]).toBe(
      `/api/v1/views/worker_detail/${WORKER_SESSION_ID}?reconcile_client_command_id=client-command-a`,
    );
    expect(urls[0]).toBe(
      `/api/v1/views/worker_detail/${WORKER_SESSION_ID}/events?cursor=1%3A1`,
    );
    expect(replica.getState().data?.worker_session_id).toBe(WORKER_SESSION_ID);
    controller.stop();
  });

  it("rejects malformed authority with zero replica mutation", async () => {
    const replica = workerReplica();
    const before = replica.getState();
    const lifecycle: FrontierViewLifecycleState[] = [];
    const { controller, streams } = controllerHarness(replica, [workerSnapshot({
      data: workerData({ session_revision: "7" }),
    })], lifecycle);

    controller.start();
    await vi.waitFor(() => expect(lifecycle.at(-1)?.status).toBe("error"));

    expect(replica.getState()).toBe(before);
    expect(streams).toHaveLength(0);
    controller.stop();
  });

  it("keeps a stopped lifecycle unchanged when command_stale arrives late", async () => {
    const replica = workerReplica();
    const lifecycle: FrontierViewLifecycleState[] = [];
    const { controller, fetcher } = controllerHarness(replica, [workerSnapshot({
      data: workerData({ session_revision: "7" }),
    })], lifecycle);
    controller.start();
    await vi.waitFor(() => expect(lifecycle.at(-1)?.status).toBe("error"));
    const stopped = lifecycle.at(-1);
    const connection = replica.getState().connection;

    controller.reconcileCommandStale();

    expect(lifecycle.at(-1)).toBe(stopped);
    expect(replica.getState().connection).toBe(connection);
    expect(fetcher).toHaveBeenCalledTimes(1);
    controller.stop();
  });

  it("classifies future schema identity-first", async () => {
    const matchingLifecycle: FrontierViewLifecycleState[] = [];
    const matching = controllerHarness(workerReplica(), [{
      ...workerSnapshot(),
      schema_version: "frontier.projection_snapshot.v2",
    }], matchingLifecycle);
    matching.controller.start();
    await vi.waitFor(() => expect(matchingLifecycle.at(-1)?.status)
      .toBe("client_upgrade_required"));
    expect(matching.streams).toHaveLength(0);

    const foreignLifecycle: FrontierViewLifecycleState[] = [];
    const foreign = controllerHarness(workerReplica(), [{
      ...workerSnapshot(),
      schema_version: "frontier.projection_snapshot.v2",
      view_id: "session-foreign",
    }], foreignLifecycle);
    foreign.controller.start();
    await vi.waitFor(() => expect(foreignLifecycle.at(-1)?.status).toBe("error"));
    expect(foreignLifecycle.at(-1)?.status).not.toBe("client_upgrade_required");
    matching.controller.stop();
    foreign.controller.stop();
  });

  it("commits exact-next Delta and ignores same-epoch duplicate without recovery", async () => {
    const replica = workerReplica();
    const { controller, fetcher, streams } = controllerHarness(replica, [workerSnapshot()]);
    controller.start();
    await vi.waitFor(() => expect(streams).toHaveLength(1));

    streams[0].emit("projection_delta", workerDelta(), "1:2");
    expect(replica.getState().data?.runtime_health).toBe("Suspect");
    const committed = replica.getState();
    streams[0].emit("projection_delta", workerDelta({
      delta_id: "worker-duplicate-1",
      view_cursor: 1,
    }), "1:1");

    expect(replica.getState()).toBe(committed);
    expect(fetcher).toHaveBeenCalledTimes(1);
    controller.stop();
  });

  const heartbeat = {
    schema_version: "frontier.projection_heartbeat.v1",
    view_type: "worker_detail", view_id: WORKER_SESSION_ID,
    view_epoch: 1, view_cursor: 2,
  };

  it("recovers a missing tail only from a valid leading heartbeat on the current stream", async () => {
    const second = deferred<Response>();
    const replica = workerReplica();
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(workerSnapshot()))
      .mockImplementationOnce(async () => second.promise);
    const { controller, streams, urls } = controllerHarness(replica, [], [], fetcher);
    controller.start();
    await vi.waitFor(() => expect(streams).toHaveLength(1));
    const stream = streams[0];
    stream.open();
    const submit = vi.fn(async () => ({ command_id: "server-accept" }));
    await replica.submitCommand({
      clientCommandId: "client-accept",
      action: "task.accept",
      submit,
      isDefinitiveFailure: () => false,
    });
    const before = replica.getState();
    expect(before.pendingCommands).toHaveLength(1);
    for (const patch of [
      { schema_version: "unknown" }, { view_id: "different" }, { view_type: "task_summary" },
      { view_epoch: 2 }, { view_epoch: "1" }, { view_cursor: "2" }, { view_cursor: 2.5 },
      { view_cursor: 2 ** 53 }, { view_cursor: 0 }, { view_cursor: 1 },
    ]) stream.emit("projection_heartbeat", { ...heartbeat, ...patch });
    expect(replica.getState()).toBe(before);
    expect(fetcher).toHaveBeenCalledTimes(1);

    // The first delta disappeared. EventSource still has an empty lastEventId.
    stream.emit("projection_heartbeat", heartbeat);
    expect(stream.closed).toBe(true);
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(replica.getState().cursor).toEqual(before.cursor);
    expect(replica.getState().data).toBe(before.data);
    expect(replica.getState().pendingCommands).toEqual(before.pendingCommands);
    expect(fetcher.mock.calls[1][0]).toContain("?reconcile_client_command_id=client-accept");

    second.resolve(jsonResponse(workerSnapshot({
      view_cursor: 2, projection_version: 2,
      command_receipts: [{ client_command_id: "client-accept", command_id: "server-accept" }],
    })));
    await vi.waitFor(() => expect(streams).toHaveLength(2));
    expect(replica.getState().pendingCommands).toEqual([]);
    expect(submit).toHaveBeenCalledTimes(1);
    expect(urls[1]).toContain("cursor=1%3A2");
    stream.emit("projection_heartbeat", { ...heartbeat, view_cursor: 3 });
    streams[1].emit("projection_heartbeat", heartbeat);
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(streams[1].closed).toBe(false);
    controller.stop();
  });

  const acceptedIds = { client_command_id: "lost-accept", command_id: "server-accept" };

  it.each(["response first", "delta first"])("checks a projected acceptance after an ambiguous response (%s)", async (order) => {
    vi.useFakeTimers();
    const replica = workerReplica();
    const receipt = deferred<Response>();
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(workerSnapshot()))
      .mockReturnValueOnce(receipt.promise);
    const { controller, streams, urls } = controllerHarness(replica, [], [], fetcher);
    controller.start();
    await vi.advanceTimersByTimeAsync(0);
    streams[0].open();
    const http = deferred<{ command_id: string }>();
    const submit = vi.fn(() => http.promise);
    const result = replica.submitCommand({
      clientCommandId: acceptedIds.client_command_id, action: "accept", submit, isDefinitiveFailure: () => false,
    });
    const loseResponse = async () => {
      http.reject(new Error("truncated response"));
      await expect(result).rejects.toThrow("truncated response");
    };
    const emit = () => streams[0].emit("projection_delta", workerDelta(acceptedIds), "1:2");
    if (order === "response first") await loseResponse();
    else emit();
    expect(fetcher).toHaveBeenCalledTimes(1);
    if (order === "response first") emit();
    else await loseResponse();

    expect(replica.getState().cursor?.sequence).toBe(2);
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(fetcher.mock.calls[1][0]).toContain("?reconcile_client_command_id=lost-accept");
    expect(replica.getState().pendingCommands).toHaveLength(1);
    expect(streams[0].closed).toBe(true);
    receipt.resolve(jsonResponse(workerSnapshot({
      view_cursor: 2, projection_version: 2, command_receipts: [acceptedIds],
    })));
    await vi.advanceTimersByTimeAsync(0);
    expect(replica.getState().pendingCommands).toEqual([]);
    expect(urls[1]).toContain("cursor=1%3A2");
    expect(submit).toHaveBeenCalledTimes(1);
    controller.stop();
  });

  it.each([true, false])("finishes a receipt check when a follow-up settles in flight (receipt: %s)", async (found) => {
    vi.useFakeTimers();
    const replica = workerReplica();
    const acceptance = deferred<{ command_id: string }>();
    const followUp = deferred<{ command_id: string }>();
    const receipt = deferred<Response>();
    const latest = workerSnapshot({
      view_cursor: 3, projection_version: 3, command_receipts: found ? [acceptedIds] : [],
    });
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(workerSnapshot()))
      .mockReturnValueOnce(receipt.promise)
      .mockResolvedValueOnce(jsonResponse(latest));
    const { controller, streams, urls } = controllerHarness(replica, [], [], fetcher);
    controller.start();
    await vi.advanceTimersByTimeAsync(0);
    streams[0].open();
    const accepted = replica.submitCommand({
      clientCommandId: acceptedIds.client_command_id, action: "accept",
      submit: () => acceptance.promise, isDefinitiveFailure: () => false,
    });
    streams[0].emit("projection_delta", workerDelta(acceptedIds), "1:2");
    const follow = replica.submitCommand({
      clientCommandId: "next", action: "follow-up", submit: () => followUp.promise, isDefinitiveFailure: () => false,
    });
    streams[0].emit("projection_delta", workerDelta({
      client_command_id: "next", command_id: "server-next", delta_id: "follow",
      view_cursor: 3, base_projection_version: 2, result_projection_version: 3,
    }), "1:3");
    acceptance.reject(new Error("truncated"));
    await expect(accepted).rejects.toThrow("truncated");
    expect(fetcher.mock.calls[1][0]).toContain("reconcile_client_command_id=next");
    followUp.resolve({ command_id: "server-next" });
    await follow;
    receipt.resolve(jsonResponse(workerSnapshot({
      view_cursor: 3, projection_version: 3, command_receipts: [acceptedIds],
    })));
    await vi.advanceTimersByTimeAsync(0);
    expect(fetcher).toHaveBeenCalledTimes(3);
    expect(fetcher.mock.calls[2][0]).toBe(`${fetcher.mock.calls[0][0]}?reconcile_client_command_id=lost-accept`);
    expect(replica.getState().pendingCommands).toHaveLength(found ? 0 : 1);
    expect(urls[1]).toContain("cursor=1%3A3");
    streams[1].emit("projection_heartbeat", { ...heartbeat, view_cursor: 3 });
    await vi.advanceTimersByTimeAsync(44_999);
    expect(fetcher).toHaveBeenCalledTimes(3);
    controller.stop();
  });

  it.each(["older position", "conflicting command"])("rejects a receipt with %s after a lost response", async (failure) => {
    vi.useFakeTimers();
    const replica = workerReplica();
    const stale = workerSnapshot({ command_receipts: [acceptedIds] });
    const conflict = workerSnapshot({
      view_cursor: 2, projection_version: 2,
      command_receipts: [{ ...acceptedIds, command_id: "another" }],
    });
    const { controller, fetcher, streams, lifecycle } = controllerHarness(replica, [
      workerSnapshot(), ...(failure === "older position" ? [stale] : [conflict, conflict]),
    ]);
    controller.start();
    await vi.advanceTimersByTimeAsync(0);
    await expect(replica.submitCommand({
      clientCommandId: acceptedIds.client_command_id, action: "accept",
      submit: async () => { throw new Error("lost"); }, isDefinitiveFailure: () => false,
    })).rejects.toThrow("lost");
    streams[0].emit("projection_delta", workerDelta(acceptedIds), "1:2");
    await vi.advanceTimersByTimeAsync(180_000);
    expect(replica.getState().cursor?.sequence).toBe(2);
    expect(replica.getState().pendingCommands).toHaveLength(1);
    expect(fetcher).toHaveBeenCalledTimes(failure === "older position" ? 2 : 3);
    expect(lifecycle.at(-1)?.status).toBe("error");
    expect(streams).toHaveLength(1);
    controller.stop();
  });

  it("keeps the pending acceptance without a receipt and does not loop on repeated evidence", async () => {
    vi.useFakeTimers();
    const replica = workerReplica();
    const { controller, streams, fetcher } = controllerHarness(replica, [
      workerSnapshot(), workerSnapshot({ view_cursor: 2, projection_version: 2 }),
    ]);
    controller.start();
    await vi.advanceTimersByTimeAsync(0);
    const submit = vi.fn(async () => { throw new Error("lost"); });
    await expect(replica.submitCommand({
      clientCommandId: acceptedIds.client_command_id, action: "accept", submit, isDefinitiveFailure: () => false,
    })).rejects.toThrow("lost");
    streams[0].emit("projection_delta", workerDelta(acceptedIds), "1:2");
    await vi.advanceTimersByTimeAsync(0);
    expect(streams).toHaveLength(2);
    streams[1].emit("projection_delta", workerDelta({
      ...acceptedIds, delta_id: "next-3", view_cursor: 3, base_projection_version: 2, result_projection_version: 3,
    }), "1:3");
    for (let i = 0; i < 6; i++) {
      await vi.advanceTimersByTimeAsync(15_000);
      streams[1].emit("projection_heartbeat", { ...heartbeat, view_cursor: 3 });
    }
    expect(replica.getState().cursor?.sequence).toBe(3);
    expect(replica.getState().pendingCommands).toHaveLength(1);
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(submit).toHaveBeenCalledTimes(1);
    controller.stop();
  });

  it.each([
    ["accept", { command_id: "server-accept" }],
    ["accept", { ...acceptedIds, client_command_id: "another" }],
    ["steer", acceptedIds],
  ] as const)("skips speculative receipt checks for %s with %j", async (action, ids) => {
    vi.useFakeTimers();
    const replica = workerReplica();
    const { controller, streams, fetcher } = controllerHarness(replica, [workerSnapshot()]);
    controller.start();
    await vi.advanceTimersByTimeAsync(0);
    await expect(replica.submitCommand({
      clientCommandId: acceptedIds.client_command_id, action, submit: async () => { throw new Error("lost"); },
      isDefinitiveFailure: () => false,
    })).rejects.toThrow("lost");
    streams[0].emit("projection_delta", workerDelta(ids), "1:2");
    streams[0].emit("projection_heartbeat", heartbeat);
    expect(replica.getState().cursor?.sequence).toBe(2);
    expect(replica.getState().pendingCommands).toHaveLength(1);
    expect(fetcher).toHaveBeenCalledTimes(1);
    controller.stop();
  });

  it("checks a silent Worker stream without resolving or resending a pending command", async () => {
    vi.useFakeTimers();
    const replica = workerReplica();
    const second = deferred<Response>();
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(workerSnapshot()))
      .mockReturnValueOnce(second.promise);
    const { controller, streams, urls } = controllerHarness(replica, [], [], fetcher);
    controller.start();
    await vi.advanceTimersByTimeAsync(0);
    const stream = streams[0];
    stream.open();
    const submit = vi.fn(async () => ({ command_id: "server-accept" }));
    await replica.submitCommand({
      clientCommandId: "client-accept", action: "task.accept", submit, isDefinitiveFailure: () => false,
    });
    await vi.advanceTimersByTimeAsync(44_999);
    expect(fetcher).toHaveBeenCalledTimes(1);
    stream.emit("projection_heartbeat", { ...heartbeat, view_id: "foreign" });
    stream.emit("projection_heartbeat", { ...heartbeat, view_cursor: 0 });
    stream.emit("projection_heartbeat", { ...heartbeat, view_cursor: "1" });
    await vi.advanceTimersByTimeAsync(1);
    expect(stream.closed).toBe(true);
    expect(fetcher.mock.calls[1][0]).toContain("?reconcile_client_command_id=client-accept");
    expect(replica.getState().pendingCommands).toHaveLength(1);
    stream.emit("projection_delta", workerDelta(), "1:2");
    await vi.advanceTimersByTimeAsync(180_000);
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(replica.getState().cursor?.sequence).toBe(1);
    second.resolve(jsonResponse(workerSnapshot({
      view_cursor: 2, projection_version: 2,
      command_receipts: [{ client_command_id: "client-accept", command_id: "server-accept" }],
    })));
    await vi.advanceTimersByTimeAsync(0);
    expect(urls[1]).toContain("cursor=1%3A2");
    expect(replica.getState().pendingCommands).toEqual([]);
    expect(submit).toHaveBeenCalledTimes(1);
    controller.stop();
    await vi.advanceTimersByTimeAsync(300_000);
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  it("renews silence only on current evidence and backs off across idle reconnects", async () => {
    vi.useFakeTimers();
    const next = workerSnapshot({ view_cursor: 2, projection_version: 2 });
    const { controller, streams, fetcher } = controllerHarness(workerReplica(), [
      workerSnapshot(), next, next, next, next, next,
    ]);
    controller.start();
    await vi.advanceTimersByTimeAsync(0);
    streams[0].open();
    for (let n = 0; n < 6; n++) {
      await vi.advanceTimersByTimeAsync(15_000);
      streams[0].emit("projection_heartbeat", { ...heartbeat, view_cursor: 1 });
    }
    await vi.advanceTimersByTimeAsync(40_000);
    streams[0].emit("projection_delta", workerDelta(), "1:2");
    expect(fetcher).toHaveBeenCalledTimes(1);
    for (const [index, delay] of [45_000, 90_000, 180_000, 180_000].entries()) {
      await vi.advanceTimersByTimeAsync(delay - 1);
      expect(streams).toHaveLength(index + 1);
      const stream = streams[index];
      stream.emit("projection_delta", workerDelta(), "1:2");
      if (index) streams[index - 1].emit("projection_heartbeat", heartbeat);
      await vi.advanceTimersByTimeAsync(1);
      expect(stream.closed).toBe(true);
      expect(streams).toHaveLength(index + 2);
      streams[index + 1].open();
    }
    streams[4].emit("projection_heartbeat", heartbeat);
    await vi.advanceTimersByTimeAsync(45_000);
    expect(fetcher).toHaveBeenCalledTimes(6);
    controller.stop();
  });

  it.each([
    { epoch: 1, cursor: 9, version: 9, accepted: false },
    { epoch: 2, cursor: 2, version: 3, accepted: false },
    { epoch: 2, cursor: 3, version: 2, accepted: false, afterControl: true },
    { epoch: 2, cursor: 4, version: 4, accepted: true },
    { epoch: 3, cursor: 1, version: 1, accepted: true },
  ])("keeps the trusted position through conflicting silence receipts %o", async ({ epoch, cursor, version, accepted, afterControl }) => {
    vi.useFakeTimers();
    const replica = workerReplica();
    const receipt = { client_command_id: "client-accept", command_id: "server-accept" };
    const { controller, fetcher, streams, lifecycle } = controllerHarness(replica, [
      workerSnapshot({ view_epoch: 2, view_cursor: 3, projection_version: 3 }),
      ...(afterControl ? [workerSnapshot({ view_epoch: 2, view_cursor: 3, projection_version: 3 })] : []),
      workerSnapshot({ view_epoch: 2, view_cursor: 4, projection_version: 4,
        command_receipts: [{ ...receipt, command_id: "wrong" }] }),
      workerSnapshot({ view_epoch: epoch, view_cursor: cursor, projection_version: version,
        command_receipts: [receipt] }),
    ]);
    controller.start();
    await vi.advanceTimersByTimeAsync(0);
    if (afterControl) {
      streams[0].emit("resync_required", {
        schema_version: "frontier.projection_control.v1", event_type: "resync_required",
        view_type: "worker_detail", view_id: WORKER_SESSION_ID,
        view_epoch: 2, snapshot_cursor: 3, reason: "cursor_future",
      });
      await vi.advanceTimersByTimeAsync(0);
    }
    await replica.submitCommand({
      clientCommandId: receipt.client_command_id, action: "task.accept",
      submit: async () => ({ command_id: receipt.command_id }), isDefinitiveFailure: () => false,
    });
    await vi.advanceTimersByTimeAsync(45_000);
    expect(fetcher).toHaveBeenCalledTimes(afterControl ? 4 : 3);
    expect(fetcher.mock.calls.at(-1)?.[0]).toBe(fetcher.mock.calls.at(-2)?.[0]);
    expect(replica.getState().cursor).toMatchObject(accepted ? { epoch, sequence: cursor } : { epoch: 2, sequence: 3 });
    expect(replica.getState().projectionVersion).toBe(accepted ? version : 3);
    expect(replica.getState().pendingCommands).toHaveLength(accepted ? 0 : 1);
    expect(streams).toHaveLength((afterControl ? 2 : 1) + Number(accepted));
    if (!accepted) expect(lifecycle.at(-1)?.status).toBe("error");
    controller.stop();
  });

  it.each([
    { trigger: "close", queued: false, other: false },
    { trigger: "close", queued: false, other: true },
    { trigger: "silence", queued: false, other: false },
    { trigger: "silence", queued: true, other: false },
    { trigger: "heartbeat", queued: false, other: false },
    { trigger: "heartbeat", queued: true, other: false },
    { trigger: "manual", queued: false, other: false },
    { trigger: "manual", queued: true, other: false, closeUnavailable: true },
    { trigger: "resync", queued: false, other: false },
    { trigger: "resync", queued: true, other: false },
    { trigger: "resync", queued: true, other: false, unavailable: true },
    { trigger: "resync", queued: false, other: false, unavailable: true },
    { trigger: "gap", queued: false, other: false },
    { trigger: "gap", queued: true, other: false },
    { trigger: "disconnect", queued: false, other: false },
    { trigger: "disconnect", queued: true, other: false },
  ])("refreshes a Worker read after acceptance settles %o", async ({ trigger, queued, other, unavailable, closeUnavailable }) => {
    vi.useFakeTimers();
    const replica = workerReplica();
    const reset = vi.spyOn(replica, "beginManualRetry");
    const http = deferred<{ command_id: string }>();
    const submit = vi.fn(() => http.promise);
    const first = deferred<Response>();
    const fresh = deferred<Response>();
    const accepted = { task_status: "completed", task_status_label: "Accepted" };
    const closed = (cursor: number, runtime: string) => workerSnapshot({
      view_cursor: cursor, projection_version: cursor, available_actions: [],
      data: workerData({ ...accepted, status: "closed", status_tone: "danger", runtime_health: runtime }),
    });
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(workerSnapshot()))
      .mockReturnValueOnce(first.promise);
    if (closeUnavailable) fetcher.mockResolvedValueOnce(new Response(null, { status: 503 }));
    fetcher.mockReturnValueOnce(fresh.promise)
      .mockResolvedValueOnce(jsonResponse(closed(4, "No active runtime")));
    const { controller, streams, urls } = controllerHarness(replica, [], [], fetcher);
    controller.start();
    await vi.advanceTimersByTimeAsync(0);
    streams[0].open();
    if (other) {
      await expect(replica.submitCommand({
        clientCommandId: "unknown-queue", action: "queue",
        submit: async () => { throw new Error("lost"); }, isDefinitiveFailure: () => false,
      })).rejects.toThrow("lost");
    }
    const result = replica.submitCommand({
      clientCommandId: acceptedIds.client_command_id, action: "accept", submit, isDefinitiveFailure: () => false,
    });
    streams[0].emit("projection_delta", workerDelta({
      ...acceptedIds, payload: { ...workerDelta().payload, data: workerData(accepted), available_actions: [] },
    }), "1:2");
    expect(replica.getState().data?.task_status_label).toBe("Accepted");
    // Only the current resync control can correct a future cursor.
    const nextCursor = trigger === "resync" ? 1 : 3;
    if (trigger === "heartbeat") {
      streams[0].emit("projection_heartbeat", { ...heartbeat, view_cursor: 3 });
    } else if (trigger === "gap") {
      streams[0].emit("projection_delta", workerDelta({
        delta_id: "cleanup-4", view_cursor: 4, base_projection_version: 3, result_projection_version: 4,
      }), "1:4");
    } else if (trigger === "disconnect") {
      streams[0].onerror?.();
      await vi.advanceTimersByTimeAsync(10);
    } else if (trigger === "manual") {
      controller.manualRetry();
    } else if (trigger === "resync") {
      streams[0].emit("resync_required", {
        schema_version: "frontier.projection_control.v1", event_type: "resync_required",
        view_type: "worker_detail", view_id: WORKER_SESSION_ID,
        view_epoch: 1, snapshot_cursor: nextCursor, reason: "cursor_future",
      });
    } else if (trigger === "silence") {
      await vi.advanceTimersByTimeAsync(45_000);
    }
    if (trigger === "close" || queued) controller.reconcileCommandStale();
    const requested = (index: number) => new URL(String(fetcher.mock.calls[index][0]), "http://localhost")
      .searchParams.getAll("reconcile_client_command_id");
    const remaining = other ? ["unknown-queue"] : [];
    expect(requested(1)).toEqual(["lost-accept", ...remaining]);
    expect(streams[0].closed).toBe(true);

    // The matching HTTP response arrives after the detail GET captured its client ID.
    http.resolve({ command_id: acceptedIds.command_id });
    await result;
    expect(replica.getState().pendingCommands.map((c) => c.clientCommandId)).toEqual(remaining);
    first.resolve(unavailable ? new Response(null, { status: 503 }) : jsonResponse(workerSnapshot({
      view_cursor: nextCursor, projection_version: nextCursor, command_receipts: [acceptedIds],
    })));
    await vi.advanceTimersByTimeAsync(0);
    // A close can take over either before the failure or while waiting to retry.
    if (unavailable && !queued) controller.reconcileCommandStale();
    expect(replica.getState().cursor?.sequence).toBe(2);
    expect(streams).toHaveLength(1);
    expect(fetcher).toHaveBeenCalledTimes(3);
    expect(requested(2)).toEqual(remaining);
    if (closeUnavailable) {
      // The independently queued close owns this read and its transport backoff.
      await vi.advanceTimersByTimeAsync(9);
      expect(fetcher).toHaveBeenCalledTimes(3);
      await vi.advanceTimersByTimeAsync(1);
      expect(fetcher).toHaveBeenCalledTimes(4);
      expect(requested(3)).toEqual(remaining);
    }
    expect(reset).toHaveBeenCalledTimes(trigger === "manual" ? 1 : 0);

    fresh.resolve(jsonResponse(closed(nextCursor, "Draining")));
    await vi.advanceTimersByTimeAsync(0);
    expect(urls[1]).toContain(`cursor=1%3A${nextCursor}`);
    expect(replica.getState().data?.runtime_health).toBe("Draining");
    streams[1].open();
    await vi.advanceTimersByTimeAsync(44_999);
    expect(fetcher).toHaveBeenCalledTimes(closeUnavailable ? 4 : 3);
    await vi.advanceTimersByTimeAsync(1);
    expect(urls[2]).toContain("cursor=1%3A4");
    expect(replica.getState().data).toMatchObject({ ...accepted, status: "closed", runtime_health: "No active runtime" });
    expect(replica.getState().availableActions).toEqual([]);
    expect(replica.getState().pendingCommands.map((c) => c.clientCommandId)).toEqual(remaining);
    expect(submit).toHaveBeenCalledTimes(1);
    controller.stop();
  });

  it.each([
    { trigger: "return", failure: "older position" },
    { trigger: "return", failure: "transport failure" },
    { trigger: "manual", failure: "access denied" },
    { trigger: "manual", failure: "transport failure" },
    { trigger: "gap control", failure: "older position" },
  ])("stops a replacement on $failure after $trigger", async ({ trigger, failure }) => {
    vi.useFakeTimers();
    const replica = workerReplica();
    const held = deferred<Response>();
    const http = deferred<{ command_id: string }>();
    const reset = vi.spyOn(replica, "beginManualRetry");
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(workerSnapshot()))
      .mockReturnValueOnce(held.promise)
      .mockResolvedValueOnce(failure === "older position" ? jsonResponse(workerSnapshot())
        : new Response(null, { status: failure === "access denied" ? 403 : 503 }));
    const first = controllerHarness(replica, [], [], fetcher);
    first.controller.start();
    await vi.advanceTimersByTimeAsync(0);
    const pending = replica.submitCommand({
      clientCommandId: acceptedIds.client_command_id, action: "accept",
      submit: () => http.promise, isDefinitiveFailure: () => false,
    });
    first.streams[0].emit("projection_delta", workerDelta(acceptedIds), "1:2");
    let current = first;
    if (trigger === "gap control") {
      first.streams[0].emit("resync_required", {
        schema_version: "frontier.projection_control.v1", event_type: "resync_required",
        view_type: "worker_detail", view_id: WORKER_SESSION_ID,
        view_epoch: 1, snapshot_cursor: 3, reason: "cursor_gap",
      });
    } else if (trigger === "manual") {
      current.controller.manualRetry();
    } else {
      first.controller.stop();
      current = controllerHarness(replica, [], [], fetcher);
      current.controller.start();
    }
    http.resolve({ command_id: acceptedIds.command_id });
    await pending;
    held.resolve(jsonResponse(workerSnapshot({ view_cursor: 3, projection_version: 3 })));
    await vi.advanceTimersByTimeAsync(90_000);
    expect(fetcher).toHaveBeenCalledTimes(3);
    expect(reset).toHaveBeenCalledTimes(trigger === "manual" ? 1 : 0);
    expect(replica.getState().cursor?.sequence).toBe(failure === "access denied" ? undefined : 2);
    expect(current.lifecycle.at(-1)?.status).toBe("error");
    expect(current.streams.every((stream) => stream.closed)).toBe(true);
    current.controller.stop();
  });

  it.each([0, 2])("stops if a new ID replaces %i requested IDs during a Worker refresh", async (count) => {
    vi.useFakeTimers();
    const replica = workerReplica();
    const held = deferred<Response>();
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(workerSnapshot()))
      .mockReturnValueOnce(held.promise);
    const { controller, streams, lifecycle } = controllerHarness(replica, [], [], fetcher);
    controller.start();
    await vi.advanceTimersByTimeAsync(0);
    const rejected = deferred<{ command_id: string }>();
    const old = Array.from({ length: count }, (_, i) => expect(replica.submitCommand({
      clientCommandId: `old-${i}`, action: "queue",
      submit: () => rejected.promise, isDefinitiveFailure: () => true,
    })).rejects.toThrow("denied"));
    controller.reconcileCommandStale();
    if (count) rejected.reject(new Error("denied"));
    await Promise.all(old);
    await replica.submitCommand({
      clientCommandId: "new-id", action: "accept",
      submit: async () => ({ command_id: "new-command" }), isDefinitiveFailure: () => false,
    });
    held.resolve(jsonResponse(workerSnapshot({ view_cursor: 2, projection_version: 2 })));
    await vi.advanceTimersByTimeAsync(90_000);
    expect(lifecycle.at(-1)?.status).toBe("error");
    expect(replica.getState().cursor?.sequence).toBe(1);
    expect(replica.getState().pendingCommands).toHaveLength(1);
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(streams).toHaveLength(1);
    controller.stop();
  });

  it("keeps newer Worker data when the close read queues behind a silence check", async () => {
    vi.useFakeTimers();
    const replica = workerReplica();
    const held = deferred<Response>();
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(workerSnapshot({ view_cursor: 3, projection_version: 3 })))
      .mockReturnValueOnce(held.promise)
      .mockResolvedValueOnce(jsonResponse(workerSnapshot({ view_cursor: 2, projection_version: 2 })));
    const { controller, streams, lifecycle } = controllerHarness(replica, [], [], fetcher);
    controller.start();
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(45_000);
    controller.reconcileCommandStale();
    expect(fetcher).toHaveBeenCalledTimes(2);
    held.resolve(jsonResponse(workerSnapshot({ view_cursor: 4, projection_version: 4 })));
    await vi.advanceTimersByTimeAsync(0);
    expect(fetcher).toHaveBeenCalledTimes(3);
    expect(replica.getState().cursor?.sequence).toBe(4);
    expect(lifecycle.at(-1)?.status).toBe("error");
    expect(streams).toHaveLength(1);
    expect(vi.getTimerCount()).toBe(0);
    controller.stop();
  });

  it("cancels the old deadline on transport failure and retries a silent read without overlapping", async () => {
    vi.useFakeTimers();
    const { controller, streams, fetcher, urls } = controllerHarness(workerReplica(), [
      workerSnapshot(), workerSnapshot(), new Response(null, { status: 503 }),
      workerSnapshot({ view_epoch: 2, view_cursor: 0, projection_version: 1 }),
    ], [], undefined, 50);
    controller.start();
    await vi.advanceTimersByTimeAsync(44_900);
    streams[0].onerror?.();
    await vi.advanceTimersByTimeAsync(50);
    expect(streams).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(44_999);
    expect(fetcher).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1);
    expect(fetcher).toHaveBeenCalledTimes(3);
    expect(vi.getTimerCount()).toBe(1);
    await vi.advanceTimersByTimeAsync(50);
    expect(urls[2]).toContain("cursor=2%3A0");
    controller.stop();
    expect(vi.getTimerCount()).toBe(0);
  });

  it.each([
    { view_cursor: 2, projection_version: 2, trigger: "heartbeat" },
    { view_cursor: 2, projection_version: 3, trigger: "heartbeat" },
    { view_cursor: 3, projection_version: 2, trigger: "heartbeat" },
    { view_cursor: 2, projection_version: 3, trigger: "silence" },
    { view_cursor: 1, projection_version: 1, trigger: "below correction" },
    { view_cursor: 3, projection_version: 2, trigger: "below version" },
    { view_cursor: 3, projection_version: 2, trigger: "silence" },
  ])("rejects a regressing $trigger snapshot before applying receipts %o", async ({ trigger, ...old }) => {
    vi.useFakeTimers();
    const replica = workerReplica();
    const receipt = { client_command_id: "client-accept", command_id: "server-accept" };
    const { controller, streams, fetcher, lifecycle, urls } = controllerHarness(replica, [
      workerSnapshot({ view_cursor: 3, projection_version: 3 }),
      workerSnapshot({ ...old, command_receipts: [receipt] }),
      workerSnapshot({ view_cursor: 4, projection_version: 4, command_receipts: [receipt] }),
    ]);
    controller.start();
    await vi.waitFor(() => expect(streams).toHaveLength(1));
    await replica.submitCommand({
      clientCommandId: receipt.client_command_id,
      action: "task.accept",
      submit: async () => ({ command_id: receipt.command_id }),
      isDefinitiveFailure: () => false,
    });
    const before = replica.getState();
    if (trigger === "silence") await vi.advanceTimersByTimeAsync(45_000);
    else if (trigger === "heartbeat") streams[0].emit("projection_heartbeat", { ...heartbeat, view_cursor: 4 });
    else streams[0].emit("resync_required", {
      schema_version: "frontier.projection_control.v1", event_type: "resync_required",
      view_type: "worker_detail", view_id: WORKER_SESSION_ID,
      view_epoch: 1, snapshot_cursor: 2, reason: "cursor_future",
    });
    await vi.waitFor(() => expect(lifecycle.at(-1)?.status).toBe("error"));
    expect(replica.getState().cursor).toEqual(before.cursor);
    expect(replica.getState().projectionVersion).toBe(3);
    expect(replica.getState().data).toBe(before.data);
    expect(replica.getState().pendingCommands).toHaveLength(1);
    expect(streams).toHaveLength(1);
    expect(fetcher).toHaveBeenCalledTimes(2);

    controller.manualRetry();
    await vi.waitFor(() => expect(streams).toHaveLength(2));
    expect(urls[1]).toContain("cursor=1%3A4");
    expect(replica.getState().pendingCommands).toEqual([]);
    controller.stop();
  });

  it.each([
    { trigger: "heartbeat", epoch: 1, cursor: 4 },
    { trigger: "heartbeat", epoch: 2, cursor: 1 },
    { trigger: "control", epoch: 1, cursor: 2 },
  ])("resumes after partial progress, epoch replacement or explicit resync %o", async ({ trigger, epoch, cursor }) => {
    const { controller, streams, urls } = controllerHarness(workerReplica(), [
      workerSnapshot({ view_cursor: 3, projection_version: 3 }),
      workerSnapshot({ view_epoch: epoch, view_cursor: cursor, projection_version: cursor }),
    ]);
    controller.start();
    await vi.waitFor(() => expect(streams).toHaveLength(1));
    if (trigger === "heartbeat") {
      streams[0].emit("projection_heartbeat", { ...heartbeat, view_cursor: 5 });
    } else {
      streams[0].emit("resync_required", {
        schema_version: "frontier.projection_control.v1",
        event_type: "resync_required", view_type: "worker_detail", view_id: WORKER_SESSION_ID,
        view_epoch: 1, snapshot_cursor: cursor, reason: "cursor_future",
      });
    }
    await vi.waitFor(() => expect(streams).toHaveLength(2));
    expect(urls[1]).toContain(`cursor=${epoch}%3A${cursor}`);
    controller.stop();
  });

  it("bounds repeated heartbeat recovery when the replacement snapshot made no progress", async () => {
    const { controller, streams, fetcher, lifecycle } = controllerHarness(workerReplica(), [
      workerSnapshot(), workerSnapshot(),
    ]);
    controller.start();
    await vi.waitFor(() => expect(streams).toHaveLength(1));
    streams[0].emit("projection_heartbeat", heartbeat);
    await vi.waitFor(() => expect(streams).toHaveLength(2));
    streams[1].emit("projection_heartbeat", heartbeat);
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(streams[1].closed).toBe(true);
    expect(lifecycle.at(-1)?.status).toBe("error");
    controller.stop();
  });

  it("fences old Delta/open/error callbacks before an automatic Snapshot attempt", async () => {
    const second = deferred<Response>();
    const replica = workerReplica();
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(workerSnapshot()))
      .mockImplementationOnce(async () => second.promise);
    const { controller, streams } = controllerHarness(replica, [], [], fetcher);
    controller.start();
    await vi.waitFor(() => expect(streams).toHaveLength(1));
    streams[0].open();

    controller.reconcileCommandStale();
    expect(streams[0].closed).toBe(true);
    const before = replica.getState();
    streams[0].emit("projection_delta", workerDelta(), "1:2");
    streams[0].open();
    streams[0].onerror?.();
    expect(replica.getState()).toBe(before);
    expect(fetcher).toHaveBeenCalledTimes(2);

    second.resolve(jsonResponse(workerSnapshot({
      view_cursor: 2,
      projection_version: 2,
    })));
    await vi.waitFor(() => expect(streams).toHaveLength(2));
    expect(streams[1].closed).toBe(false);
    controller.stop();
  });

  it("SSE error followed by Snapshot 404 clears only the bound replica and never reconnects", async () => {
    vi.useFakeTimers();
    const bound = workerReplica();
    const unrelatedView = productionViews.worker(WORKER_SESSION_ID);
    const unrelated = new ClientViewReplica<WorkerDetailData>(
      unrelatedView.viewType,
      unrelatedView.viewId,
    );
    unrelated.commitDecodedSnapshot(unrelatedView.decoder.decodeSnapshot(workerSnapshot(), {
      requestedClientCommandIds: [],
    }));
    const unrelatedBefore = unrelated.getState();
    const command = deferred<{ command_id: string }>();
    const { controller, streams, fetcher } = controllerHarness(bound, [
      workerSnapshot(),
      new Response(null, { status: 404 }),
    ], [], undefined, 50);
    controller.start();
    await vi.waitFor(() => expect(streams).toHaveLength(1));
    void bound.submitCommand({
      clientCommandId: "client-command-pending",
      action: "steer",
      submit: () => command.promise,
      isDefinitiveFailure: () => false,
    });

    streams[0].onerror?.();
    expect(streams[0].closed).toBe(true);
    expect(fetcher).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(50);
    await vi.waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2));

    expect(bound.getState()).toMatchObject({
      sync: "empty",
      availableActions: [],
      relatedRefs: [],
      pendingCommands: [],
    });
    expect(bound.getState().data).toBeUndefined();
    expect(unrelated.getState()).toBe(unrelatedBefore);
    expect(streams).toHaveLength(1);
    command.resolve({ command_id: "server-command-late" });
    controller.stop();
  });

  it("SSE 503 probe uses one retry timer and reconnects exactly once after a later 200", async () => {
    vi.useFakeTimers();
    const replica = workerReplica();
    const { controller, streams, fetcher, urls } = controllerHarness(replica, [
      workerSnapshot(),
      new Response(null, { status: 503 }),
      workerSnapshot({ view_cursor: 3, projection_version: 3 }),
    ], [], undefined, 40);
    controller.start();
    await vi.waitFor(() => expect(streams).toHaveLength(1));

    streams[0].onerror?.();
    await vi.advanceTimersByTimeAsync(40);
    await vi.waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2));
    expect(streams).toHaveLength(1);
    expect(vi.getTimerCount()).toBe(1);

    await vi.advanceTimersByTimeAsync(80);
    await vi.waitFor(() => expect(streams).toHaveLength(2));
    expect(fetcher).toHaveBeenCalledTimes(3);
    expect(urls.at(-1)).toContain("cursor=1%3A3");
    await vi.advanceTimersByTimeAsync(160);
    expect(fetcher).toHaveBeenCalledTimes(3);
    expect(streams).toHaveLength(2);
    controller.stop();
  });

  it("bounds repeated continuity recovery until trusted progress or Manual Retry", async () => {
    const lifecycle: FrontierViewLifecycleState[] = [];
    const replica = workerReplica();
    const { controller, streams, fetcher } = controllerHarness(replica, [
      workerSnapshot(),
      workerSnapshot(),
      workerSnapshot({ view_cursor: 2, projection_version: 2 }),
    ], lifecycle);
    controller.start();
    await vi.waitFor(() => expect(streams).toHaveLength(1));
    const gap = workerDelta({ view_cursor: 3, delta_id: "gap-3" });

    streams[0].emit("projection_delta", gap, "1:3");
    await vi.waitFor(() => expect(streams).toHaveLength(2));
    streams[1].emit("projection_delta", gap, "1:3");
    expect(streams[1].closed).toBe(true);
    expect(lifecycle.at(-1)?.status).toBe("error");
    expect(fetcher).toHaveBeenCalledTimes(2);

    controller.manualRetry();
    await vi.waitFor(() => expect(streams).toHaveLength(3));
    expect(fetcher).toHaveBeenCalledTimes(3);
    controller.stop();
  });

  it("bounds replayable malformed Delta integrity independently from continuity", async () => {
    const lifecycle: FrontierViewLifecycleState[] = [];
    const { controller, streams, fetcher } = controllerHarness(workerReplica(), [
      workerSnapshot(),
      workerSnapshot(),
    ], lifecycle);
    controller.start();
    await vi.waitFor(() => expect(streams).toHaveLength(1));
    const malformed = workerDelta({ payload: { data: { worker_session_id: WORKER_SESSION_ID } } });

    streams[0].emit("projection_delta", malformed, "1:2");
    await vi.waitFor(() => expect(streams).toHaveLength(2));
    streams[1].emit("projection_delta", malformed, "1:2");

    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(streams[1].closed).toBe(true);
    expect(lifecycle.at(-1)?.status).toBe("error");
    controller.stop();
  });

  it("keeps command_stale automatic and reserves guard reset for explicit Manual Retry", async () => {
    const replica = workerReplica();
    const beginManualRetry = vi.spyOn(replica, "beginManualRetry");
    const { controller, streams, fetcher } = controllerHarness(replica, [
      workerSnapshot(),
      workerSnapshot(),
      workerSnapshot(),
    ]);
    controller.start();
    await vi.waitFor(() => expect(streams).toHaveLength(1));

    controller.reconcileCommandStale();
    await vi.waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2));
    expect(beginManualRetry).not.toHaveBeenCalled();
    controller.manualRetry();
    await vi.waitFor(() => expect(fetcher).toHaveBeenCalledTimes(3));
    expect(beginManualRetry).toHaveBeenCalledTimes(1);
    controller.stop();
  });
});

function workerReplica(): ClientViewReplica<WorkerDetailData> {
  return new ClientViewReplica<WorkerDetailData>("worker_detail", WORKER_SESSION_ID);
}

function controllerHarness(
  replica: ClientViewReplica<WorkerDetailData>,
  responses: unknown[],
  lifecycle: FrontierViewLifecycleState[] = [],
  suppliedFetcher?: typeof fetch,
  retryDelayMs = 10,
) {
  const fetcher = suppliedFetcher
    ? vi.mocked(suppliedFetcher)
    : vi.fn<typeof fetch>().mockImplementation(async () => responseFor(responses.shift()));
  const streams: FakeStream[] = [];
  const urls: string[] = [];
  const streamFactory: EventStreamFactory = (url) => {
    urls.push(url);
    const stream = new FakeStream();
    streams.push(stream);
    return stream;
  };
  const controller = new FrontierViewController({
    view: productionViews.worker(WORKER_SESSION_ID),
    replica,
    fetcher,
    streamFactory,
    retryDelayMs,
    maxRetryDelayMs: 1_000,
    onStateChange: (state) => lifecycle.push(state),
  });
  return { controller, fetcher, streams, urls, lifecycle };
}

function responseFor(value: unknown): Response {
  return value instanceof Response ? value : jsonResponse(value);
}

function jsonResponse(value: unknown): Response {
  return new Response(JSON.stringify(value), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (cause: unknown) => void;
  const promise = new Promise<T>((accept, decline) => {
    resolve = accept;
    reject = decline;
  });
  return { promise, resolve, reject };
}
