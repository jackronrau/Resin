import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { ApiError } from "../../lib/api-client";
import { pinportApi } from "./api";
import { NodeS5ActionsView } from "./NodeS5Actions";
import { findBindingsForIP, s5ButtonState } from "./s5Actions";
import type { S5Create, S5Hint, S5Lookup } from "./s5Actions";
import sampleList from "./testdata/list.json";
import type { PageResponse, Pinport } from "./types";

const ip = "192.0.2.1";
const otherIP = "192.0.2.2";
const binding = { id: "port-a", port: 4000 };
const loading = { status: "loading" } as const;
const empty = { status: "success", bindings: [] } satisfies S5Lookup;
const idle = { status: "idle" } as const;

function testDrawerStates(hint?: S5Hint) {
  const state = (lookup: S5Lookup, create: S5Create = idle) => s5ButtonState({ ip, hint, lookup, create });

  it.each([
    [null, "节点暂无出口 IP"],
    ["2001:db8::1", "IPv6 出口暂不支持固定端口"],
  ])("disables S5 for IP %s", (unsupportedIP, reasonKey) => {
    expect(s5ButtonState({ ip: unsupportedIP, hint, lookup: empty, create: idle }))
      .toEqual({ kind: "disabled", reasonKey });
  });

  it("shows loading before the lookup resolves to an existing binding", () => {
    expect(state(loading)).toEqual({ kind: "loading", hintPorts: hint?.ports ?? [] });
    expect(state({ status: "success", bindings: [binding] })).toEqual({ kind: "existing", ...binding });
  });

  it("shows a same-IP hint and ignores a different-IP hint while waiting for lookup", () => {
    expect(s5ButtonState({ ip, hint: { ip, ports: [binding.port] }, lookup: loading, create: idle }))
      .toEqual({ kind: "loading", hintPorts: [binding.port] });
    expect(s5ButtonState({ ip, hint: { ip: otherIP, ports: [4001] }, lookup: loading, create: idle }))
      .toEqual({ kind: "loading", hintPorts: [] });
  });

  it("shows the lookup error without offering create", () => {
    expect(state(loading).kind).toBe("loading");
    expect(state({ status: "error", message: "lookup failed" }))
      .toEqual({ kind: "lookup_error", message: "lookup failed" });
  });

  it("moves from loading through an empty lookup, creation and success", () => {
    expect(state(loading).kind).toBe("loading");
    expect(state(empty)).toEqual({ kind: "create" });
    expect(state(empty, { status: "pending", ip })).toEqual({ kind: "creating" });
    expect(state(empty, { status: "success", ip, binding })).toEqual({ kind: "created", ...binding });
  });

  it.each([
    [409, "CONFLICT", "IP already bound to a port"],
    [500, "INTERNAL_ERROR", "listener could not start"],
  ])("shows the backend create error for %i", (status, code, message) => {
    const error = new ApiError(status, code, message, { error: { code, message } });
    expect(state(empty)).toEqual({ kind: "create" });
    expect(state(empty, { status: "error", ip, message: error.message }))
      .toEqual({ kind: "create", error: message });
  });
}

describe("node drawer", () => {
  testDrawerStates({ ip, ports: [binding.port] });

  it("keeps waiting for lookup when node detail provides an empty hint", () => {
    expect(s5ButtonState({ ip, hint: { ip, ports: [] }, lookup: loading, create: idle }))
      .toEqual({ kind: "loading", hintPorts: [] });
  });
});

describe("quality drawer", () => {
  testDrawerStates();
});

it("create response after IP change", () => {
  const otherBinding = { id: "port-b", port: 4001 };
  const oldMutations: S5Create[] = [
    { status: "pending", ip },
    { status: "success", ip, binding },
    { status: "error", ip, message: "old IP error" },
  ];
  for (const create of oldMutations) {
    expect(s5ButtonState({ ip: otherIP, lookup: loading, create })).toEqual({ kind: "loading", hintPorts: [] });
    expect(s5ButtonState({ ip: otherIP, lookup: empty, create })).toEqual({ kind: "create" });
    expect(s5ButtonState({ ip: otherIP, lookup: { status: "success", bindings: [otherBinding] }, create }))
      .toEqual({ kind: "existing", ...otherBinding });
    expect(s5ButtonState({ ip: otherIP, lookup: { status: "error", message: "new IP error" }, create }))
      .toEqual({ kind: "lookup_error", message: "new IP error" });
  }
});

function renderActions(state: ReturnType<typeof s5ButtonState>) {
  return renderToStaticMarkup(createElement(NodeS5ActionsView, {
    ip,
    state,
    label: "",
    onLabelChange: vi.fn(),
    onCreate: vi.fn(),
    onRetry: vi.fn(),
    showToast: vi.fn(),
  }));
}

it("renders hints as text while loading, with no create or copy action", () => {
  const markup = renderActions({ kind: "loading", hintPorts: [4000, 4001] });
  expect(markup).toContain("4000, 4001");
  expect(markup).not.toMatch(/<(a|button|input)\b/);
});

it("renders a lookup error with its message and a Retry button", () => {
  const markup = renderActions({ kind: "lookup_error", message: "The lookup failed" });
  expect(markup).toContain('role="alert">The lookup failed');
  expect(markup).toMatch(/<button[^>]*>重试<\/button>/);
  expect(markup).not.toContain("设为 S5 端口");
  expect(markup).not.toContain("<input");
});

it("requests the maximum list page and returns only bindings for the supplied IP", async () => {
  const page = sampleList as PageResponse<Pinport>;
  const [first, second] = page.items;
  const list = vi.spyOn(pinportApi, "list").mockResolvedValue({
    ...page,
    items: [first, { ...second, ip: first.ip }, second],
  });
  try {
    await expect(findBindingsForIP(first.ip)).resolves.toEqual([
      { id: first.id, port: first.port },
      { id: second.id, port: second.port },
    ]);
    expect(list).toHaveBeenCalledExactlyOnceWith({ limit: 100_000 });
  } finally {
    list.mockRestore();
  }
});
