import { mapPinportExportError } from "./exportErrors";

type CopyS5LinkOptions = {
  exportFn: (format: "uri", ids: string[]) => Promise<{ body: string }>;
  clipboard?: Pick<Clipboard, "writeText"> | null;
};

export type CopyS5LinkResult =
  | { kind: "copied" | "fallback"; link: string }
  | { kind: "needs_public_host" }
  | { kind: "error"; message: string };

export async function copyS5Link(
  id: string,
  { exportFn, clipboard }: CopyS5LinkOptions,
): Promise<CopyS5LinkResult> {
  let body: string;
  try {
    ({ body } = await exportFn("uri", [id]));
  } catch (error) {
    if (mapPinportExportError(error).kind === "needs_public_host") return { kind: "needs_public_host" };
    return { kind: "error", message: error instanceof Error ? error.message : String(error) };
  }

  const link = body.split(/\r?\n/).map((line) => line.trim()).find((line) => line.startsWith("socks5://"));
  if (!link) return { kind: "error", message: "导出结果中没有 SOCKS5 链接" };
  if (!clipboard) return { kind: "fallback", link };

  try {
    await clipboard.writeText(link);
    return { kind: "copied", link };
  } catch {
    return { kind: "fallback", link };
  }
}
