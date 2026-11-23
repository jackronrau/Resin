import { pinportApi } from "./api";
import type { Pinport } from "./types";

export type S5Binding = Pick<Pinport, "id" | "port">;

export type S5Hint = { ip: string; ports: number[] };

export type S5Lookup =
  | { status: "loading" }
  | { status: "error"; message: string }
  | { status: "success"; bindings: S5Binding[] };

export type S5Create =
  | { status: "idle" }
  | { status: "pending"; ip: string }
  | { status: "success"; ip: string; binding: S5Binding }
  | { status: "error"; ip: string; message: string };

export type S5ButtonState =
  | { kind: "disabled"; reasonKey: "节点暂无出口 IP" | "IPv6 出口暂不支持固定端口" }
  | { kind: "loading"; hintPorts: number[] }
  | { kind: "lookup_error"; message: string }
  | ({ kind: "existing" | "created" } & S5Binding)
  | { kind: "create"; error?: string }
  | { kind: "creating" };

type S5StateInput = {
  ip: string | null;
  hint?: S5Hint;
  lookup: S5Lookup;
  create: S5Create;
};

export function s5ButtonState({ ip, hint, lookup, create }: S5StateInput): S5ButtonState {
  if (!ip) return { kind: "disabled", reasonKey: "节点暂无出口 IP" };
  if (ip.includes(":")) return { kind: "disabled", reasonKey: "IPv6 出口暂不支持固定端口" };
  if (lookup.status === "loading") return { kind: "loading", hintPorts: hint?.ip === ip ? hint.ports : [] };
  if (lookup.status === "error") return { kind: "lookup_error", message: lookup.message };

  const currentCreate = create.status !== "idle" && create.ip === ip ? create : undefined;
  const [binding] = lookup.bindings;
  if (binding) {
    const justCreated = currentCreate?.status === "success" && currentCreate.binding.id === binding.id;
    return { kind: justCreated ? "created" : "existing", id: binding.id, port: binding.port };
  }

  switch (currentCreate?.status) {
    case "pending":
      return { kind: "creating" };
    case "success":
      return { kind: "created", id: currentCreate.binding.id, port: currentCreate.binding.port };
    case "error":
      return { kind: "create", error: currentCreate.message };
    default:
      return { kind: "create" };
  }
}

// Matches the API's pagination limit and exceeds the number of possible ports.
const MAX_PAGE_LIMIT = 100_000;

export async function findBindingsForIP(ip: string): Promise<S5Binding[]> {
  const { items } = await pinportApi.list({ limit: MAX_PAGE_LIMIT });
  return items.filter((item) => item.ip === ip).map(({ id, port }) => ({ id, port }));
}
