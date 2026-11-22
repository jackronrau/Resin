# Resin Fork 扩展设计：IP 质量检测 + 固定 IP SOCKS5 端口

状态：已确认（2026-11-21）。本文是 af（agent-flow）规划与实现的唯一依据；需求拆分见第 9 节。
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
- 依赖 ToolHub / IPSuper 私有接口，或逆向任何站点混淆接口。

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
- 并发与限速：全局 worker 数可配置（默认 4）；每个数据源独立令牌桶限速；Scamalytics 额外低频（默认 ≤ 1 次/10s）。

### 3.2 请求路径
- 检测请求**经该 IP 背后的一个健康节点发出**（免费额度按出口 IP 计，天然分摊）。
- 复用 `internal/netutil/outbound_http.go` 的 `HTTPGetViaOutbound` 或同类出站 HTTP 能力；不要自建拨号器。
- 自查询型接口（查询"我的 IP"）与按 IP 查询型接口均可；按 IP 查询时使用记录的出口 IP。
- 若检测时实际出口 IP 与目标 IP 不一致（节点 IP 已变），丢弃该结果并触发一次出口探测。

### 3.3 数据源（均免 key，已在 hv4 实测可用）
| 类别 | 数据源 | 取用字段 | 备注 |
|---|---|---|---|
| 风险分 | proxycheck.io `https://proxycheck.io/v2/{ip}?vpn=1&asn=1&risk=1` | `risk`(0-100)、`type`、`proxy` | 免 key 约 100 次/天/IP |
| 风险分 | Scamalytics `https://scamalytics.com/ip/{ip}` 页面解析 | 欺诈分 0-100、风险等级 | **默认开启**；页面改版即失效，解析失败只禁用该源 |
| 风险分 | StopForumSpam `https://api.stopforumspam.org/api?ip={ip}&json` | `appears`、`frequency` → 映射分数 | |
| 风险分 | DNSBL（Spamhaus ZEN、Barracuda、SpamCop、DroneBL 等） | 命中数 → 映射分数 | 经 DoH（复用 `internal/outbound/secure_dns.go` 能力）；不可用时自动停用该源 |
| 类型 | ip-api `http://ip-api.com/json/{ip}?fields=status,query,countryCode,isp,org,as,asname,mobile,proxy,hosting` | `mobile`/`proxy`/`hosting` | 45 次/分钟 |
| 类型 | proxycheck（同上） | `type` | |
| 类型 | ip2location.io `https://api.ip2location.io/?ip={ip}` | `is_proxy`、`asn`、`as` | 免 key 1000 次/天 |
| 原生近似 | RDAP（`https://rdap.org/ip/{ip}` 或 IANA bootstrap） | 注册国家 | 注册国家 == GeoIP 国家 → `native=true`（UI 标注"近似"） |

- 每个数据源实现统一接口（名称、类别、限速、`Query(ctx, client, ip) (Result, error)`），失败只影响自身。
- 不使用：ipapi.is（免费版已去风险字段）、IPQS 免费页（Cloudflare 拦截）、ippure/ipsuper/ip.net.coffee（无公开 API）。
- 数据源 URL 与解析须有基于固定样本的单元测试（`testdata/` 内的响应样本），**测试不得访问外网**。

### 3.4 评分与判定（移植自 /var/lib/eenv-agent/ip_quality 脚本）
- **综合分**（移植 `live_ip_quality.py::_official_summary_score`）：
  1. 收集各数值风险源的风险值（0-100，越高越危险）；
  2. 取最高的 3 个，求均值 `mean`；
  3. 权重 `w_i = 1 / (|v_i - mean| + 1)`，`risk = Σ v_i w_i / Σ w_i`；
  4. `score = floor(100 - risk + 0.5)`；
  5. **有效风险源少于 3 个时不出综合分**（状态 `insufficient_sources`），不得用部分结果伪造高分。
- 风险值映射：proxycheck `risk` 原值；Scamalytics 分数原值；StopForumSpam：`appears=0→0`，否则 `min(100, 20 + 10*log2(1+frequency))`；DNSBL：`min(100, 命中数*35)`。映射函数集中定义、可测试。
- **IP 类型**（移植 `ip_type.py::derive_usage` 的优先级）：`mobile` > `hosting`(机房) > `residential`(家宽) > `business`(商业)；多来源投票，出现冲突时标记 `disputed=true` 并保留各来源原值。
- **合并规则**（移植 `ip_type.merge`）：新结果中"未知(null)"字段不覆盖已知值。
- 另提供 `score_ip` 风格扣分规则作为备选（不默认启用，可不实现）。

### 3.5 存储：`ext_ip_quality`（state.db）
| 列 | 类型 | 说明 |
|---|---|---|
| ip | TEXT PK | IPv4 |
| status | TEXT | `pending`/`ok`/`insufficient_sources`/`failed` |
| score | INTEGER NULL | 综合分 0-100 |
| usage | TEXT NULL | mobile/hosting/residential/business |
| usage_disputed | INTEGER | 0/1 |
| is_native | INTEGER NULL | 1/0/NULL（近似） |
| country | TEXT NULL | ISO alpha-2 小写 |
| asn | INTEGER NULL | |
| as_org | TEXT NULL | |
| blacklist_hits | INTEGER NULL | DNSBL 命中数 |
| source_count | INTEGER | 有效风险源数量 |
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
- `ipquality_workers`（默认 4）、各数据源启用开关与限速（Scamalytics 默认开启）
API：`GET/PATCH /api/v1/ext/config`。

---

## 6. WebUI
- 节点页：增加质量列（分数徽章、类型、原生近似标记），可按分数/类型/原生/ASN/国家筛选与排序。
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

R4b 与 R4c 可并行；R3 与 R5 可并行。每个需求的成功标准须可由 `scripts/af-verify.sh` 中的命令验证。
