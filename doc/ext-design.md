# Resin Fork 扩展设计：IP 质量检测 + 固定 IP SOCKS5 端口

状态：已确认（2026-11-21）；2026-11-23 修订：IP 质量数据源统一切换为自有检测服务 ipc.dokit.lol（第 3 节，需求 R7）。本文是 af（agent-flow）规划与实现的唯一依据；需求拆分见第 9 节。
本 fork 长期独立维护、不回合上游；上游新功能按需 cherry-pick。所有决策以本文为准，未写明的细节按"最少改动上游核心代码"原则决定。

---

## 1. 目标与非目标

### 1.1 目标
1. **IP 质量检测**：对节点出口 IP 做质量检测（IP 类型、风险分、ASN、黑名单、原生 IP 近似判断），持久化，在 WebUI 与 CLI 中展示、过滤、排序。
2. **固定 IP SOCKS5 端口**：一个监听端口固定绑定一个出口 IP，供 BitBrowser 等指纹浏览器使用；支持多格式导出连接信息。
3. **CLI**：`resin ctl` 子命令，覆盖上述功能，为 REST API 的薄客户端。

### 1.2 非目标（本期不做）
- 服务解锁检测（ChatGPT/Netflix 等）。
- 按质量过滤 Platform 节点池（第二期）。
- UDP（SOCKS5 UDP ASSOCIATE）、失效通知推送、每凭证独立密码、IPv6 出口。
- 逆向任何站点混淆接口（IP 质量统一走自有检测服务 ipc.dokit.lol，见第 3 节）。

---

## 2. 代码组织与 fork 维护规则

- 新代码集中放置：
  - Go：`internal/ext/ipquality/`、`internal/ext/pinport/`、`internal/ext/extapi/`（扩展 API handler）、`internal/ext/extstate/`（扩展存储与迁移）、`internal/ext/extconfig/`、`cmd/resin/ctl*.go`（CLI）。
  - 迁移：写入 `state.db`，与上游迁移完全分离（见下方"每个扩展模块使用自己的迁移目录与版本表"）。
    禁止向 `internal/state/migrations/state|cache` 添加文件（会与上游编号冲突，且 golang-migrate 会跳过"旧"版本）。
    可复用 `internal/state/migrate.go` 的 `migrateSQLiteDB(db, fsPath, migrationsTable, preHook)` 模式（同包外需复制或导出一个小包装）。
  - **每个扩展模块使用自己的迁移目录与版本表**（R2 与 R4 并行开发，任意合入顺序都必须安全；golang-migrate 在单一版本表上会静默跳过低于当前版本的新文件）：
    - R1 `extstate`：`internal/ext/extstate/migrations/`，版本表 `ext_schema_migrations`（扩展配置等基础表）；并提供通用函数 `Migrate(db *sql.DB, fsys fs.FS, dir, table string) error` 供各模块调用。
    - R2 `ipquality`：`internal/ext/ipquality/migrations/`，版本表 `ext_ipquality_schema_migrations`，从 `000001` 编号。
    - R4 `pinport`：`internal/ext/pinport/migrations/`，版本表 `ext_pinport_schema_migrations`，从 `000001` 编号。
    - 之后的新模块同理：一个模块一个目录、一张版本表，彼此不共享编号。
  - WebUI：`webui/src/features/ext*/`，路由与菜单的接入点最小化。
- **核心代码触点**（上游文件的修改）必须：
  1. 尽量是一行级"钩子调用"或接口注入；
  2. 在 `PATCHES.md` 登记（文件、函数、目的、所属需求）。
- 存储选择：两张扩展表都放 `state.db`（强持久化）。**不放 `cache.db`**：cache.db 按设计可丢弃重建，而质量检测结果"永不重测"。

---

## 3. IP 质量检测（internal/ext/ipquality）

### 3.1 检测对象与时机
- 检测单位是**出口 IP**（IPv4），不是节点。多节点共享一个 IP 时只测一次。
- 触发：
  - 出口探测得到**新 IP**（库中无记录）时入队。钩子位置：`internal/topology/pool.go` 的 `UpdateNodeEgressIP` 或其后的 feedback 应用处（`internal/topology/feedback.go` 设置 `SetEgressIP` 处），以回调/观察者方式通知扩展，不在核心中写扩展逻辑。
  - 启动时扫描：已有出口 IP 中无质量记录的入队。
  - 手动重测：API/CLI/WebUI 触发，覆盖旧结果。
- **永不自动重测**：IP 已有完整结果则不再检测（出口 IP 不变不重测）。
- 队列优先级：已绑定固定端口的 IP > 健康节点的 IP > 其他。
- 并发：全局 worker 数可配置（默认 4）。检测服务为自有服务，不做额外限速；服务不可用时按现有退避重试。
- 切换到检测服务（R7）时，已有记录全部置为待检测并重新检测一次；之后仍遵守“永不自动重测”。

### 3.2 检测服务与请求路径（R7 起）
- 唯一数据来源：自有检测服务，默认地址 `https://ipc.dokit.lol`（`ipquality_service_url` 可配置）。只调用 `GET /check?ip=<ip>`（ippure、ipsuper、net_coffee 三源并发，单次约 6–9 秒）；不调用 `include=risk`（更慢，且不提供 `summary.risk`）。`GET /health` 用于统计页的服务可用性。
- 请求由 Resin 主机**直接发出**，不经节点：服务按 `ip` 参数查询，与调用方 IP 无关。每次尝试的超时由 `ipquality_service_timeout` 控制（默认 60s）。
- `/check` 遇到 HTTP 429/502/503/504、传输错误或单次尝试超时，最多重试两次，依次等待 2s 和 5s，各乘以 0.8–1.2 的随机系数。429/503 响应的整数秒 `Retry-After` 与退避时间取较大值，等待最多 30s。父请求取消或超时会立即终止检测。`/health` 只尝试一次。
- 响应为 schema v2：顶层 `ok`、`complete`、`requested`、`summary`、`sources.<name>{ok,status,ms,via,error,data}`。样本见 `internal/ext/ipquality` 的 `testdata/`（来源：`/var/lib/eenv-agent/testdata/ipc-samples/`）。
- 原来的七个自建数据源（proxycheck、Scamalytics、StopForumSpam、DNSBL、ip-api、ip2location、RDAP）及其配置、限速器全部删除。

### 3.3 字段映射
| 我们的字段 | 来自 `summary` |
|---|---|
| score | `100 - risk`（四舍五入，夹在 0–100）；`risk` 为空时用 `trust`；两者都为空 → 状态 `insufficient_sources`、score 为空 |
| usage | `flags.mobile=true` → mobile；否则 `network_type=datacenter` 或 `flags.datacenter=true` → hosting；否则 `network_type=residential` 或 `flags.residential=true` → residential；其他已知 `network_type` → business；都未知 → 空 |
| usage_disputed | `flags.datacenter` 与 `flags.residential` 同时为 true，或 `network_type` 与 flags 矛盾时为 true |
| is_native | `flags.native`（直接采用，不再标“近似”） |
| country / asn / as_org | `country_code`（转小写）/ `asn` / `asn_org` |
| blacklist_hits | `flags` 中 proxy、vpn、tor、abuser 为 true 的个数（全为空则空） |
| source_count | `sources` 中 `ok=true` 的来源数 |
| risk_scores_json | 每个来源一项：`{"source":名称,"ok":..,"ms":..,"error":..}`，另附 `summary.risk`、`risk_level`、`risk_source`、`trust`、`verdict` |
| raw_json | 完整 `/check` 响应（截断上限 64KiB） |

- `complete=false` 或部分来源失败：仍按 `summary` 出结果，失败来源记入 risk_scores_json。HTTP 失败、超时或 `ok=false` → 状态 `failed`，按退避重试。
- 合并规则保留：新结果中为空的字段不覆盖已知值（手动重测同样适用）。
- 旧的“至少 3 个风险源才出分”和逆距离加权规则取消。

### 3.4 兼容性
- 允许破坏性更新：API 字段、扩展配置键、`ext_ip_quality` 的列含义均可调整；新增 ipquality 迁移（不改旧迁移文件）。
- 统计接口中的“各源可用性”改为检测服务的健康状态与连续失败次数。

### 3.5 存储：`ext_ip_quality`（state.db）
| 列 | 类型 | 说明 |
|---|---|---|
| ip | TEXT PK | IPv4 |
| status | TEXT | `pending`/`ok`/`insufficient_sources`/`failed` |
| score | INTEGER NULL | 综合分 0-100 |
| usage | TEXT NULL | mobile/hosting/residential/business |
| usage_disputed | INTEGER | 0/1 |
| is_native | INTEGER NULL | 1/0/NULL（R7 起直接取检测服务 `flags.native`） |
| country | TEXT NULL | ISO alpha-2 小写 |
| asn | INTEGER NULL | |
| as_org | TEXT NULL | |
| blacklist_hits | INTEGER NULL | R7 起为风险标记（proxy/vpn/tor/abuser）命中数 |
| source_count | INTEGER | R7 起为成功的检测服务来源数 |
| risk_scores_json | TEXT | `[{"source":"proxycheck","value":0},...]` |
| raw_json | TEXT | 各源原始响应（截断上限 64KiB/源） |
| checked_at_ns | INTEGER | |
| updated_at_ns | INTEGER | |

### 3.6 API（均在管理 API 之下，沿用现有鉴权与分页约定）
- `GET /api/v1/ext/ip-quality`：列表。过滤：`min_score`、`max_score`、`usage`（多值）、`native`、`country`、`asn`、`status`、`has_pinned_port`；排序：`score`、`checked_at`、`country`、`asn`；分页 `limit/offset`。
- `GET /api/v1/ext/ip-quality/{ip}`：详情（含各源明细与原始数据）。
- `POST /api/v1/ext/ip-quality/{ip}/actions/recheck`：手动重测（异步，返回 202）。
- `GET /api/v1/ext/ip-quality/stats`：队列长度、已完成数、各状态计数、各源可用性。
- 节点列表扩展：在现有节点列表响应中附加质量摘要字段（`quality_score`、`quality_usage`、`quality_native`），并支持按这些字段过滤/排序（实现方式：扩展层查询后合并，或在节点 API 中注入可选的 enricher；核心改动登记 PATCHES.md）。
- 节点列表的 `pinned_ports` 按升序列出出口 IP 绑定的端口（含停用绑定），无绑定时返回 `[]`。`has_pinned_port=true` 筛选有绑定的节点，`false` 筛选无绑定的节点。仅接受这两个值，筛选先于分页和出口 IP 去重计数。

---

## 4. 固定 IP SOCKS5 端口（internal/ext/pinport）

### 4.1 语义
- **一个端口 ↔ 一个出口 IP**（绑定 IP，不绑定节点）。端口号在生命周期内不变。
- 路由：在"当前出口 IP == 绑定 IP 且健康"的节点中选择；优先上次使用的节点（`preferred_node_hash`），失败则切换到同 IP 的其他节点（IP 不变，不算"切换"）。不经过 Platform/租约逻辑。
- 状态：`active`（≥2 个可用节点）、`degraded`（仅 1 个）、`down`（0 个，**拒绝新连接**）、`disabled`。
- `down` 后若再次出现该 IP 的可用节点，自动恢复为 active/degraded（IP 未变）。
- **不自动更换 IP**。提供推荐：同国家优先、健康、未被占用优先（即使允许 force_shared，未被占用的 IP 也排在已占用的前面）、质量分降序（无质量分排后）、类型与原 IP 相同加分。本期不做同城市加分（GeoIP 只有国家；为此新增城市查询会引入额外的外部配额问题），以后有城市数据源再加。切换须手动调用 API/CLI/WebUI；切换后端口号不变。
- 一个 IP 默认只能绑定一个端口；`force_shared=true` 可强制共用。
- **排除公共池**：全局开关（默认开）。开启时，被端口占用的 IP 对应节点不参与任何 Platform 的路由选择；已有租约保留到自然过期，但不再新分配到这些 IP。实现为对 Platform 可路由视图（`internal/platform/routableview.go` 相关）的过滤注入，核心改动登记 PATCHES.md。
- 端口使用中的节点，出口探测间隔缩短（默认 5 分钟），以尽快发现 IP 变化；发现 IP 变化即把该节点移出该端口的候选集合。

### 4.2 监听与认证
- 固定端口使用**扩展自带的 SOCKS5 监听**（`internal/ext/pinport`，只实现 RFC 1928 CONNECT 与 RFC 1929 用户名/密码认证），不接入上游 inbound demux（`cmd/resin/inbound_demux.go`），也不另起 sing-box inbound。理由：固定端口只需要 SOCKS5，接入 demux 会把上游的连接登记与关闭语义牵进来，维护和审查成本高。监听自己跟踪从 accept 起的全部连接，关闭时强制断开。拒绝时按协议阶段回包：问候阶段 `05 FF`，CONNECT 阶段 `REP=0x02`；被拒连接对上游零拨号。
- 认证：统一使用 `RESIN_PROXY_TOKEN` 作为密码；**用户名任意**（导出时用备注/环境名作用户名）。token 为空时允许免认证（与现有行为一致）。
- 认证失败按来源 IP 限速；可选客户端 IP 白名单（全局配置，默认关）。
- 请求日志：固定端口流量只记连接级日志（不记逐请求明细）；提供每端口累计流量与当前连接数。

### 4.3 端口分配
- 全局配置：`pinport_port_start`（默认 20000）、`pinport_port_end`（默认 20999）。应避开系统临时端口段（hv4 为 32768–60999）。
- 创建时可手动指定端口或自动分配最小空闲端口；绑定失败返回明确错误。
- hv4 调试环境：只能使用回环 3000–5999（见第 8 节），调试时配置为 4000–4999。

### 4.4 存储：`ext_pinned_ports`（state.db）
| 列 | 类型 | 说明 |
|---|---|---|
| id | TEXT PK | UUID |
| port | INTEGER UNIQUE | |
| ip | TEXT | 绑定出口 IP |
| label | TEXT | 备注/环境名（导出用户名默认值） |
| force_shared | INTEGER | 0/1 |
| enabled | INTEGER | 0/1 |
| preferred_node_hash | TEXT NULL | |
| created_at_ns / updated_at_ns | INTEGER | |
| last_switched_at_ns | INTEGER NULL | |
| switch_history_json | TEXT | 最近 N 次切换（from_ip, to_ip, at） |

运行态（不落库或进 cache）：状态、可用节点数、当前连接数、累计字节。

### 4.5 API
- `GET /api/v1/ext/pinned-ports`（过滤 `status`、`country`、`label`；含质量摘要）
- `POST /api/v1/ext/pinned-ports`（`ip` 必填，`port`/`label`/`force_shared` 可选）
- `POST /api/v1/ext/pinned-ports/batch`（按条件批量分配：`country`、`usage`、`min_score`、`native`、`count`、`label_prefix`）
- `GET|PATCH|DELETE /api/v1/ext/pinned-ports/{id}`（PATCH 可改 label/enabled/force_shared）
- `GET /api/v1/ext/pinned-ports/{id}/recommendations`（替代 IP 推荐列表）
- `POST /api/v1/ext/pinned-ports/{id}/actions/switch`（`to_ip` 必填；端口不变）
- `GET /api/v1/ext/pinned-ports/export?format=...&ids=...`

### 4.6 导出格式（模板化，可扩展）
- `uri`：`socks5://user:pass@host:port`
- `hpup`：`host:port:user:pass`
- `upahp`：`user:pass@host:port`
- `csv`：`label,host,port,user,pass,ip,country,timezone`
- `json`
- `bitbrowser`：BitBrowser 批量导入格式（字段：代理类型 socks5、host、port、用户名、密码、备注；以其官方导入模板列顺序为准，实现时附样例到 `testdata/`）
- `host` 取全局配置 `public_host`（必填后才能导出）；用户名默认 label；附带国家（本期不导出时区：GeoIP 只有国家，按国家推算时区对多时区国家会出错；csv 的 timezone 列留空）。
- 导出说明中提示：本端口不支持 UDP，BitBrowser 中 WebRTC 应设为"替换"或"禁用"。

---

## 5. 扩展配置（internal/ext/extconfig）
存于 state.db 扩展表或扩展迁移新增的 key-value 表（不修改上游 `system_config` 结构）。可热更新：
- `public_host`（导出用）
- `pinport_port_start` / `pinport_port_end`
- `pinport_exclude_from_pool`（默认 true）
- `pinport_egress_probe_interval`（默认 5m）
- `pinport_client_allowlist`（CIDR 列表，空=不限制）
- `ipquality_workers`（默认 4）、`ipquality_service_url`（默认 `https://ipc.dokit.lol`）、`ipquality_service_timeout`（默认 60s）；R7 删除各数据源启用开关与限速
- `ipquality_failed_retry_interval`（默认 15m，允许 1m–24h，含边界，支持热更新）

R7b 中，周期 reconcile 仅在 `failed` 记录距 `checked_at` 已达到重试间隔，且最近一次 `/health` 检查未显示服务不健康时重新入队。手动重测仍可直接触发，启动扫描仍仅将没有质量记录的出口 IP 入队。

API：`GET/PATCH /api/v1/ext/config`。

---

## 6. WebUI
- 节点页：增加质量列（分数徽章、类型、原生标记），可按分数/类型/原生/ASN/国家筛选与排序。
- 新页面"IP 质量"：按 IP 汇总；详情抽屉展示各源分数与原始数据；手动重测按钮；队列进度。
- 新页面"固定端口"：列表（状态、IP、国家、质量、连接数、流量）、创建/批量创建、推荐与切换、导出（选择格式、复制/下载）。
- 新页面或分区"扩展设置"：第 5 节配置。
- 中英文文案走现有 i18n（`webui/src/i18n`）。

## 7. CLI：`resin ctl`
- 与服务端同一二进制，新增子命令；连接参数：`--server`（默认 `http://127.0.0.1:2260`）、`--token`（或 `RESIN_ADMIN_TOKEN`）。
- 命令：
  - `resin ctl ip list [--min-score N] [--usage residential,...] [--native] [--country us] [--sort score] [--limit N] [--json]`
  - `resin ctl ip show <ip>` / `resin ctl ip recheck <ip>`
  - `resin ctl port list|create|batch|show|delete|enable|disable`
  - `resin ctl port recommend <id>` / `resin ctl port switch <id> --to <ip>`
  - `resin ctl port export [--format bitbrowser|uri|hpup|upahp|csv|json] [--ids ...]`
  - `resin ctl config get|set`
- 输出默认表格，`--json` 输出原始 JSON。CLI 不包含业务逻辑。

---

## 8. 测试与验证（hv4 环境约束）
- **验证入口**：`bash scripts/af-verify.sh go [pkgs...]`、`bash scripts/af-verify.sh web`、`bash scripts/af-verify.sh full`。
  - `go test` 必须经 `/usr/local/libexec/eenv/go-verify/go`（脚本自动加入 PATH）在仅回环的网络命名空间中运行；直接运行 `go test` 会因沙箱拦截回环端口而大量失败。
  - 隔离运行器设置 `GOPROXY=off`：**不得新增模块依赖**，除非已在模块缓存中（新增依赖须在计划中标明并由人工预下载）。
  - gofmt/eslint 只检查改动文件（上游已有遗留问题）。
- 单元测试不得访问外网；数据源解析用 `testdata/` 样本；出站 HTTP 用 httptest 假服务。
- 真实联调（人工/冒烟，不进 af 验收）：
  - 数据：`/var/lib/eenv-agent/Resin/snapshot-20261121T165516+0800/`（只读，**每次复制到 `/var/lib/eenv-agent/testdata/run-*/` 再用**；其 `.env.live-reference` 指向线上数据，禁止使用）。
  - 调试实例：`RESIN_LISTEN_ADDRESS=127.0.0.1 RESIN_PORT=3260`，固定端口段 4000–4999，显式传入全部 env，不在任何含 `.env` 的目录运行。
  - 可用测试节点（hv4 放行）：socks 136.169.95.66:1080、178.183.230.79:1080、77.38.226.10:12345、45.61.188.134:44499；http 118.68.29.252:3128、103.187.162.109:7777、187.150.208.235:999（47.76.92.36:1088 不稳定）。45.61.188.134 的出口在快照中为 IPv6、实测为 IPv4，可用于验证"出口变化才重测"。
  - 线上实例 127.0.0.1:2260/2261 属于生产，禁止访问或占用。

---

## 9. 需求拆分（af 需求，依次提交）
| 编号 | 需求 | 依赖 | 主要范围 |
|---|---|---|---|
| R1 | 扩展基础：扩展存储与独立迁移表、扩展配置（第 5 节）、扩展 API 路由注册、`PATCHES.md` 登记机制 | — | `internal/ext/extstate`、`internal/ext/extconfig`、`internal/ext/extapi`、`internal/api/server.go`（注册钩子）、`cmd/resin` 装配 |
| R2 | IP 质量后端：数据源、评分、调度队列、存储、API、出口变化钩子 | R1 | `internal/ext/ipquality`、`internal/topology`（钩子）、`internal/api`（节点列表质量字段） |
| R4a | 固定端口核心：迁移与存储、绑定快照、按 IP 选节点与同 IP 备援、扩展自带 SOCKS5 监听、服务逻辑（创建/启停/删除/切换/端口分配/启动加载）；全部经接口注入、用假实现测试，**不改上游文件** | R1 | `internal/ext/pinport/**` |
| R4b | 固定端口接入上游：基于 topology 的节点来源与拨号适配、公共池排除（仅新分配）、探测间隔提示、启动与关闭装配 | R4a | `internal/ext/pinport/**`、`internal/routing`、`internal/probe`、`cmd/resin/app_runtime.go` |
| R4c | 固定端口管理接口：REST（第 4.5 节）、推荐、批量创建、导出格式 | R4a | `internal/ext/pinport/**` |
| R3 | IP 质量 WebUI：节点页质量列/筛选/排序、IP 质量页 | R2 | `webui/src/features/ext*`、节点页最小接入 |
| R5 | 固定端口 WebUI 与导出界面、扩展设置页 | R4b、R4c（质量列使用 R2 数据） | `webui/src/features/ext*` |
| R6 | `resin ctl` CLI | R2、R4b、R4c | `cmd/resin/ctl*.go`、`internal/ext/ctl` |
| R7 | IP 质量数据源切换为自有检测服务（第 3.2–3.4 节）：删除七个自建源，新增 /check 客户端与字段映射、迁移与全量重检、配置与设置页、IP 质量页文案 | R5 | `internal/ext/ipquality/**`、`internal/ext/extconfig`、`webui/src/features/ext*`、`cmd/resin`（测试/装配如需） |

R4b 与 R4c 可并行；R3 与 R5 可并行。每个需求的成功标准须可由 `scripts/af-verify.sh` 中的命令验证。
