import { readFileSync } from "node:fs";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { DataTable } from "../../components/ui/DataTable";
import { ApiError } from "../../lib/api-client";
import { createNodeQualityColumns } from "../extQuality/NodeQualityColumns";
import { parseNodeQualityParams } from "../extQuality/nodeQueryParams";
import { applyQualityDraft, buildNodeListParams, initNodeQualityState } from "../extQuality/nodeQualityState";
import { nodeS5Hint } from "../extQuality/nodeS5";
import type { NodeSummary } from "../nodes/types";
import { NodeS5Actions, NodeS5ActionsView } from "./NodeS5Actions";
import { resolveDeepLinkPort } from "./pinnedPortsPageState";
import { s5ButtonState } from "./s5Actions";
import type { S5Binding, S5ButtonState, S5Create, S5Lookup } from "./s5Actions";
import { copyS5Link } from "./s5Link";
import { S5Toasts } from "./S5Toasts";
import portList from "./testdata/list.json";

const [, { id, port, ip }] = portList.items;
const binding = { id, port };
const node: NodeSummary = {
  node_hash: "node-1",
  created_at: "2025-01-01T00:00:00Z",
  enabled: true,
  chain_proxy: false,
  has_outbound: true,
  failure_count: 0,
  tags: [],
  egress_ip: ip,
  quality_score: null,
  quality_usage: null,
  quality_native: null,
  pinned_ports: [port],
};

function render(element: ReactElement, queryClient = new QueryClient()) {
  return renderToStaticMarkup(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>{element}</MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("has_pinned_port filter", () => {
  it.each([true, false])("round-trips has_pinned_port=%s from the URL to the request", (pinned) => {
    const state = initNodeQualityState(`?has_pinned_port=${pinned}`);
    const request = buildNodeListParams(new URLSearchParams(), state.applied, state.sort);

    expect(state.applied).toEqual({ pinned });
    expect(request.get("has_pinned_port")).toBe(String(pinned));
    expect(parseNodeQualityParams(request).filters).toEqual({ pinned });
  });

  it("removes has_pinned_port from the request when All is applied", () => {
    const search = "?has_pinned_port=true";
    const state = initNodeQualityState(search);
    const all = applyQualityDraft({ ...state, draft: { ...state.draft, pinned: undefined } });
    const request = buildNodeListParams(new URLSearchParams(search), all.applied, all.sort);

    expect(request.has("has_pinned_port")).toBe(false);
  });

  it("rejects TRUE in the parser and initializes the page with empty filters", () => {
    const search = "?has_pinned_port=TRUE";
    const params = new URLSearchParams(search);
    expect(() => parseNodeQualityParams(params)).toThrow(RangeError);

    const state = initNodeQualityState(search);
    expect(state.draft).toEqual({});
    expect(state.applied).toEqual({});
    expect(buildNodeListParams(params, state.applied, state.sort).has("has_pinned_port")).toBe(false);
  });
});

describe("node to port navigation", () => {
  it.each([
    { linkedPort: port, result: { id } },
    { linkedPort: 4999, result: { notFound: 4999 } },
  ])("resolves the rendered node link for port $linkedPort", ({ linkedPort, result }) => {
    const columns = createNodeQualityColumns((key) => key, vi.fn(), () => "");
    const markup = render(<DataTable columns={columns} data={[{ ...node, pinned_ports: [linkedPort] }]} />);
    const href = markup.match(/<a\b[^>]*\bhref="([^"]+)"/)?.[1] ?? "";

    expect(href).toBe(`/pinned-ports?port=${linkedPort}`);
    expect(resolveDeepLinkPort(new URL(href, "https://resin.example.test").search, portList.items))
      .toEqual(result);
  });
});

const createButton = /<button\b[^>]*>设为 S5 端口<\/button>/;

function renderActions(state: S5ButtonState) {
  return render(
    <NodeS5ActionsView
      ip={ip}
      state={state}
      label=""
      onLabelChange={vi.fn()}
      onCreate={vi.fn()}
      onRetry={vi.fn()}
      showToast={vi.fn()}
    />,
  );
}

function expectBindingActions(markup: string) {
  expect(markup).toContain(`<span class="mono">${port}</span>`);
  expect(markup).toMatch(/<button\b[^>]*>复制 SOCKS5 链接<\/button>/);
  expect(markup).toContain(`href="/pinned-ports?port=${port}">查看端口</a>`);
}

describe.each([
  { title: "S5 actions: node drawer", hintPorts: nodeS5Hint([node], node), expectedHintPorts: [port] },
  { title: "S5 actions: quality drawer", hintPorts: undefined, expectedHintPorts: [] },
])("$title", ({ hintPorts, expectedHintPorts }) => {
  const empty: S5Lookup = { status: "success", bindings: [] };
  const found: S5Lookup = { status: "success", bindings: [binding] };
  const state = (lookup: S5Lookup, create: S5Create = { status: "idle" }) =>
    s5ButtonState({ ip, hint: hintPorts, lookup, create });

  function renderWithBindings(bindings: S5Binding[]) {
    const queryClient = new QueryClient();
    queryClient.setQueryData(["ext-pinned-ports", "list", "by-ip", ip], bindings);
    return render(<NodeS5Actions ip={ip} hintPorts={hintPorts} />, queryClient);
  }

  it("shows the existing port, its copy button and a link to view it", () => {
    const existing = state(found);
    expect(existing).toEqual({ kind: "existing", ...binding });
    expectBindingActions(renderActions(existing));
    expectBindingActions(renderWithBindings([binding]));
  });

  it("shows a loading marker and any same-IP hint while the lookup is pending", () => {
    const loading = state({ status: "loading" });
    expect(loading).toEqual({ kind: "loading", hintPorts: expectedHintPorts });
    const markup = renderActions(loading);
    expect(markup).toContain('role="status"');
    expect(markup).toContain("正在查询 SOCKS5 固定端口…");
    expect(markup.includes(`<span class="mono">${port}</span>`)).toBe(expectedHintPorts.length > 0);
    expect(markup).not.toMatch(createButton);
  });

  it("shows the lookup error and a Retry button without a create button", () => {
    const message = "Pinned port lookup failed";
    const lookupError = state({ status: "error", message });
    expect(lookupError).toEqual({ kind: "lookup_error", message });
    const markup = renderActions(lookupError);
    expect(markup).toContain(`role="alert">${message}</p>`);
    expect(markup).toMatch(/<button\b[^>]*>重试<\/button>/);
    expect(markup).not.toMatch(createButton);
  });

  it("offers the create button when the lookup returns no bindings", () => {
    const create = state(empty);
    expect(create).toEqual({ kind: "create" });
    expect(renderActions(create)).toMatch(createButton);
    expect(renderWithBindings([])).toMatch(createButton);
  });

  it("shows the new binding after creation succeeds and updates the lookup", () => {
    expect(state(empty, { status: "pending", ip })).toEqual({ kind: "creating" });

    const created = state(found, { status: "success", ip, binding });
    expect(created).toEqual({ kind: "created", ...binding });
    expectBindingActions(renderActions(created));
  });

  it("shows the 409 conflict message and keeps the create button available", () => {
    const error = new ApiError(409, "CONFLICT", "IP already bound to a port", null);
    const failed = state(empty, { status: "error", ip, message: error.message });
    expect(failed).toEqual({ kind: "create", error: error.message });
    const markup = renderActions(failed);
    expect(markup).toContain(`role="alert">${error.message}</p>`);
    expect(markup).toMatch(createButton);
  });
});

describe("copy S5 link", () => {
  it("copies the first SOCKS5 link from the URI export fixture", async () => {
    const body = readFileSync(new URL("./testdata/uri.golden", import.meta.url), "utf8");
    const [link] = body.split("\n");
    const exportFn = vi.fn().mockResolvedValue({ body });
    const writeText = vi.fn().mockResolvedValue(undefined);

    await expect(copyS5Link(id, { exportFn, clipboard: { writeText } })).resolves.toEqual({ kind: "copied", link });
    expect(exportFn).toHaveBeenCalledExactlyOnceWith("uri", [id]);
    expect(writeText).toHaveBeenCalledExactlyOnceWith(link);
  });

  it("returns needs_public_host on a 400 and renders the extension settings toast link", async () => {
    const error = new ApiError(400, "INVALID_ARGUMENT", "public_host: required", null);
    const exportFn = vi.fn().mockRejectedValue(error);
    await expect(copyS5Link(id, { exportFn })).resolves.toEqual({ kind: "needs_public_host" });

    const markup = render(
      <S5Toasts
        toasts={[{
          id: 1,
          tone: "error",
          text: "导出前请先配置公网主机",
          link: { to: "/ext-settings", label: "前往扩展设置" },
        }]}
        onDismiss={vi.fn()}
      />,
    );
    expect(markup).toMatch(/<a\b[^>]*href="\/ext-settings"[^>]*>前往扩展设置<\/a>/);
  });
});
