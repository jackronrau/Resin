export const EXT_SETTINGS_ZH_TO_EN = {
  "扩展设置": "Extension settings",
  "管理连接导出、固定端口和 IP 质量检测的全局设置。": "Manage global settings for connection exports, pinned ports, and IP quality checks.",
  "正在加载扩展设置…": "Loading extension settings…",
  "无法加载扩展设置。": "Could not load extension settings.",
  "重试": "Retry",
  "导出": "Export",
  "公开主机名或 IP": "Public hostname or IP",
  "用于固定端口连接信息的导出。请填写不带端口的主机名或 IP 地址。": "Used in pinned-port connection exports. Enter a hostname or IP address without a port.",
  "固定端口配置": "Pinned ports",
  "起始端口": "Start port",
  "结束端口": "End port",
  "从公共池排除已绑定的 IP": "Exclude pinned IPs from shared pools",
  "出口探测间隔": "Egress probe interval",
  "每个端口所用节点的出口探测间隔，可填 10s 至 24h。": "How often to probe the egress of nodes used by pinned ports. Enter 10s to 24h.",
  "客户端白名单": "Client allowlist",
  "每行填写一个 IP 地址或 CIDR 网段。留空则不限制来源 IP。": "Enter one IP address or CIDR block per line. Leave blank to allow any source IP.",
  "IP 质量检测": "IP quality",
  "检测服务 URL": "Check service URL",
  "检测服务超时": "Check service timeout",
  "可填 1s 至 5m。": "Enter 1s to 5m.",
  "并发工作数": "Workers",
  "对账间隔": "Reconcile interval",
  "失败重试间隔": "Failed retry interval",
  "重置": "Reset",
  "保存": "Save",
  "正在保存…": "Saving…",
  "扩展设置已保存。": "Extension settings saved.",
  "无法保存扩展设置。": "Could not save extension settings.",
  "第 {{line}} 行：{{message}}": "Line {{line}}: {{message}}",
  "必须是不带端口的主机名或 IP 地址。": "Enter a bare hostname or IP address.",
  "必须在 1 到 65535 之间。": "Enter a value between 1 and 65535.",
  "必须大于或等于起始端口。": "Enter a value at or above the start port.",
  "必须在 10s 到 24h 之间。": "Enter a duration between 10s and 24h.",
  "必须是 CIDR 网段或 IP 地址。": "Enter a CIDR block or IP address.",
  "必须在 1 到 64 之间。": "Enter a value between 1 and 64.",
  "必须大于 0s。": "Enter a duration greater than 0s.",
  "必须在 1m 到 24h 之间。": "Enter a duration between 1m and 24h.",
  "必须是包含主机且不含查询参数或片段的 HTTP 或 HTTPS 绝对 URL。": "Enter an absolute HTTP or HTTPS URL with a host and no query or fragment.",
  "必须在 1s 到 5m 之间。": "Enter a duration between 1s and 5m.",
  "请输入有效的时长，例如 1.5s 或 1h30m。": "Enter a valid duration such as 1.5s or 1h30m.",
} as const;

type SettingsKey = keyof typeof EXT_SETTINGS_ZH_TO_EN;

const ERROR_LABELS = new Map<string, SettingsKey>([
  ["must be a bare hostname or IP literal", "必须是不带端口的主机名或 IP 地址。"],
  ["must be between 1 and 65535", "必须在 1 到 65535 之间。"],
  ["must be greater than or equal to pinport_port_start", "必须大于或等于起始端口。"],
  ["must be between 10s and 24h", "必须在 10s 到 24h 之间。"],
  ["must be a CIDR prefix or IP address", "必须是 CIDR 网段或 IP 地址。"],
  ["must be between 1 and 64", "必须在 1 到 64 之间。"],
  ["must be greater than 0s", "必须大于 0s。"],
  ["must be between 1m and 24h", "必须在 1m 到 24h 之间。"],
  ["must be an absolute HTTP or HTTPS URL with a host and without a query or fragment", "必须是包含主机且不含查询参数或片段的 HTTP 或 HTTPS 绝对 URL。"],
  ["must be between 1s and 5m", "必须在 1s 到 5m 之间。"],
  ["invalid duration", "请输入有效的时长，例如 1.5s 或 1h30m。"],
]);

export function translateFieldMessage(t: (key: SettingsKey) => string, message: string) {
  const key = ERROR_LABELS.get(message);
  return key ? t(key) : message;
}
