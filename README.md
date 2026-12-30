<div align="center">

# LaterCtl

**服务器进程管理控制台 · Git Webhook 自动部署 · 机器人通知**

`git push` 一下，自动拉代码、重启服务、发通知 —— 一个二进制搞定

[![Go](https://img.shields.io/badge/Go-1.21%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![MySQL](https://img.shields.io/badge/MySQL-5.7%2B-4479A1?logo=mysql&logoColor=white)](https://www.mysql.com/)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)

</div>

---

## 核心功能

- **Git Webhook 自动部署**：GitLab / GitHub 仓库 push 到指定分支 → `git pull --ff-only` → 前置脚本 → 重启 / 启动服务 → 写日志 → 发机器人通知
- **服务管理**：网页添加 / 编辑 / 删除服务，启动、停止、重启、强杀、更新代码、强制更新，批量操作、状态筛选、操作日志中心
- **项目自动识别**：按目录识别 Go / EasySwoole / PHP-FPM 并填充命令与端口；Go 项目统一走 LaterCtl 共享启动脚本
- **机器人通知**：飞书 / 钉钉 / 企业微信（按 URL 自动识别），成功失败不同颜色，支持模板与 **@ 提交人**
- **在线配置**：`/settings` 多标签页管理应用、数据库、默认机器人、启动脚本模板，多数修改刷新即生效
- **MCP 日志与代码查询**：内置 MCP Server（Streamable HTTP），让 AI 助手查询服务状态、自动发现并读取各服务的运行日志、全文检索服务代码

默认访问：`http://127.0.0.1:10000`（默认监听 `0.0.0.0`）

## 快速开始

环境要求：Go 1.21+、MySQL 5.7+、Linux（端口 / 进程检测依赖 `netstat`、`kill`、`/proc`）

```bash
git clone https://github.com/crazykun/LaterCtl.git
cd LaterCtl

# 方式一：首次直接运行，进页面初始化数据库（http://127.0.0.1:10000）
go run .

# 方式二：手动建库导入后，构建并后台启动（推荐）
mysql -u root -p -e "CREATE DATABASE later_ctl CHARACTER SET utf8mb4;"
mysql -u root -p later_ctl < db.sql
./restart.sh
```

> [!TIP]
> 服务器部署用**不纳入 Git 的 `dev.yml`** 保存数据库等专属配置（`restart.sh` 自动以 `-c dev.yml` 启动并复制模板），`git pull` 不会覆盖。
> 数据库连接写在 `dev.yml` / `config.yml`，其余运行配置（应用、服务地址、通知、启动模板）存在 `ctl_config` 表。

## 🔔 Git Webhook 自动部署

```mermaid
flowchart LR
    A["git push（如 dev）"] --> B["GitLab / GitHub Webhook"]
    B --> C{"校验 Token<br/>分支 / 去重"}
    C -->|通过| D["git pull --ff-only"]
    D --> E["重启前置脚本<br/>pre_restart_cmd"]
    E --> F["重启 / 启动服务<br/>auto_restart"]
    F --> G["写操作日志<br/>+ 异步发通知"]
    C -->|跳过| H["返回 200<br/>ignored + reason"]
```

**GitLab 配置**（GitHub 同理，见折叠区）：

1. 编辑服务 → 复制 **Webhook 地址**：`http://<服务地址>/api/v1/webhook/service/<服务ID>/<webhook_token>`（服务地址在 `/settings` 配，支持域名 / IP）
2. GitLab 项目 → **Settings → Webhooks**：URL 粘贴地址，Secret token 可选填 `webhook_token`，Trigger 勾 **Push events**（建议 All branches，由 LaterCtl 按服务分支过滤），内网自签证书 / HTTP 关 **SSL verification**
3. 保存后可点 **Test → Push events**，或点编辑弹窗里的「测试」按钮模拟一次真实推送

**服务上可配置的部署项**：

| 字段 | 说明 |
| :--- | :--- |
| **Webhook 分支** | 只处理推送到该分支的事件（默认 `dev`），且要求服务目录当前检出分支一致 |
| **更新代码后自动重启** | 开启：更新后重启 / 启动；关闭：只拉代码不动进程 |
| **重启前置脚本** | 拉取后、重启前执行（单条简单命令，如 `go mod tidy`），失败中止更新 |
| **更新后发送通知 + 通知 Webhook** | 通知地址留空则用 `/settings` 默认机器人 |
| **Webhook Token** | 每个服务自动生成，等同部署权限，勿外泄 |

> [!WARNING]
> Webhook 更新只做 `git pull --ff-only`：本地有未提交修改会失败，需手动处理或使用「强制更新」（`checkout -f → clean -f → pull → 前置脚本 → 重启`，会丢弃本地修改）。

<details>
<summary>📋 跳过规则与注意事项（点击展开）</summary>

- 非 push 事件、tag 推送、推送分支与配置分支不一致、目录检出分支不一致、重复 commit → **跳过本次更新（不更新、不通知）**
- 跳过或正常接收都返回 HTTP 200：**GitLab 显示 “Hook executed successfully: HTTP 200” 只代表请求被接收**，响应 body 的 `ignored: true` + `reason` 才是跳过原因（可在 GitLab Webhook 请求记录里点开查看）
- 跳过事件不写操作日志、不发通知；拉取 / 前置脚本 / 重启失败会写日志并发失败通知
- GitLab Webhook 是项目级的，任何分支 push 都会回调，由各服务的分支配置 / 校验过滤
- GitHub 配置：Settings → Webhooks → Add webhook，Content type 选 `application/json`，Secret 可选填 `webhook_token`（校验 `X-Hub-Signature-256`），Trigger 勾 Just the push event
- 手动更新：`POST /api/v1/cmd/update/:id`；强制更新：`POST /api/v1/cmd/force-update/:id`

</details>

## 🤖 机器人通知

Webhook 部署后异步发送，按 URL 自动识别渠道：**飞书 / Lark**（交互卡片，绿成功 / 红失败）、**钉钉**（Markdown ✅/❌）、**企业微信**（Markdown 颜色标题）。通知地址：服务自己的「通知 Webhook」优先，否则 `/settings` 默认机器人。

**同一次 push 自动合并通知**：同一仓库、分支、commit 且发往同一机器人的多个服务，在最后一条结果到达后等待 **1 秒**静默期，合并为一张汇总卡片；公共的变更内容与操作人只显示一次，各项目保留发布状态、端口、目录、服务管理链接及错误信息。不同提交或不同机器人不会合并，单服务项目仍使用原通知格式。等待时间可在 `/settings` →「机器人通知」调整（`0–60` 秒，支持小数秒与毫秒精度，如 `1.5`，保存即生效；`0` 表示不额外等待）。

默认标题 `<服务名称> 更新成功 / 失败`，默认正文：

| 字段 | 示例 |
| :--- | :--- |
| 📦 项目 | 服务名（可点击跳转仓库） |
| 🔌 端口 | `9507` |
| 👤 操作人 | 最新提交人（可自动 **@**） |
| 📄 变更内容 | 提交说明；merge 提交展开实际合入的提交与分支 |
| 📁 部署目录 | `/data/wwwroot/app` |
| ✅ 发布状态 | 成功 / ❌ 失败（附错误信息） |
| 🕒 时间 | `2026-12-21 10:09:10` |
| 🔗 服务管理 | 打开控制台并定位到该服务（`?service_id=`） |

**@ 提交人**：`/settings` → 机器人通知 →「@ 提交人映射」，每行 `Git用户名 | 飞书UserID/OpenID | 钉钉手机号 | 企微UserID`（后三列按需填）。命中时操作人一行自动 @（飞书 `<at id=xx>`、钉钉 `@手机号`、企微 `<@userid>`），未匹配保持纯文本。

<details>
<summary>📋 模板可用变量（点击展开）</summary>

标题模板、通用模板、飞书附加内容模板均支持 Go `text/template`，可在 `/settings` 自定义：

- **通用模板**：用于钉钉、企业微信及飞书结构化卡片发送失败时的降级通知，保留原 `notify.template` 配置。
- **飞书附加内容模板**：`notify.feishu_template`，插入固定结构化卡片的变更内容之后，支持 Markdown；留空不显示，不需要编写卡片 JSON。
- **飞书显示字段**：`notify.feishu_fields` 可配置仓库、分支、端口、部署目录、操作人、时间，默认全部显示；项目名称、发布状态、失败摘要和控制台入口始终保留。

`ServiceName`、`Port`、`Dir`、`ProjectUrl`、`ConsoleUrl`、`ProjectPath`、`ReleaseNotes`、`CommitAuthor`、`CommitSha`、`CommitShort`、`ServiceId`、`Ref`、`Branch`、`TaskId`、`TaskUrl`、`Action`、`ActionText`、`Status`、`StatusText`、`Updated`、`Error`、`Output`、`CommandOutput`、`Time`

聚合通知额外提供 `ServiceCount`、`SuccessCount`、`FailedCount` 和 `Services`（项目列表，每项均支持上述项目字段），可用 `{{range .Services}}...{{end}}` 自定义逐项排版。飞书单项目与聚合通知统一使用 JSON 2.0 结构化卡片：双列仓库/分支信息、紧凑服务表格（名称/端口/状态/部署目录）、单个控制台按钮与灰字页脚，失败时展示错误摘要；接口不支持新组件时自动回退到兼容卡片。其他渠道保留引用块格式。标题最多展示前三个项目名，操作人和时间置底；自定义标题模板仍应用于聚合通知，单项目与聚合飞书通知共用结构化卡片及飞书附加内容模板；其他渠道使用通用模板。

</details>

## 🧩 项目识别与启动脚本

添加 / 编辑服务时按目录自动识别（也可点「识别命令」）：

- **Go 项目**（`go.mod`）：`cmd_start` 指向 LaterCtl 共享脚本 `scripts/go-start.sh`（位于 LaterCtl 自身目录，启动时自动生成，不再往业务项目写 `start.sh`）。脚本以当前目录=业务项目目录运行：先 `go mod tidy` → 后台启动可执行文件（`app` / `server` / `main` / `later_ctl` / `api`），支持追加启动参数（如 `-c etc/local.yaml`）
- **EasySwoole 项目**：自动选 `/usr/local/php*/bin/php` 最高版本，填 `easyswoole server start -d` / `server stop`；重启留空由 LaterCtl 执行「停止 + 启动」
- **PHP-FPM 项目**：命令留空，更新代码只同步不重启；端口可留空（**默认 80**），多个 PHP-FPM 可共用 80
- 端口识别：EasySwoole 读 `dev.php`；go-zero 读 `etc/*.yaml` 的 `Port` / `ListenOn`
- 启动模板在 `/settings` 维护，编辑服务时可点「快速模板」一键填充

## 🔌 MCP 日志与代码查询

首页顶部「MCP」按钮打开配置弹窗：打开「启用 MCP」后复制 JSON 配置到 Claude Code、Cursor、Cherry Studio 等客户端，即可让 AI 助手查看服务状态、排查日志、检索代码。内网共用场景默认**无需访问令牌**；需要限制访问时可在弹窗中开启「需要访问令牌」。

```json
{
  "mcpServers": {
    "laterctl": {
      "type": "http",
      "url": "http://192.0.2.10:10000/api/v1/mcp"
    }
  }
}
```

<details>
<summary>提供的工具与日志发现规则</summary>

| 工具 | 说明 |
| --- | --- |
| `list_services` | 列出全部服务（id、名称、端口、运行状态） |
| `get_service_status` | 单个服务详情 + 最近操作日志（启动 / 停止 / 更新等操作记录） |
| `list_service_logs` | 自动发现服务目录下的运行日志文件 |
| `read_service_log` | 读取日志尾部（默认 200 行，最多 2000 行），支持 `keyword` 过滤 |
| `search_service_code` | 在服务代码目录内全文搜索（Go 正则，默认忽略大小写），返回文件、行号与匹配行 |
| `read_service_file` | 读取代码文件片段（带行号，默认 200 行，最多 400 行），用于查看搜索结果的上下文 |
| `restart_service` | 重启服务（未运行时直接启动）。**需开启「允许 AI 执行管理操作」** |
| `start_service` / `stop_service` | 启动 / 停止服务。**需开启「允许 AI 执行管理操作」** |
| `update_service` | 拉取最新代码并按服务配置决定是否重启。**需开启「允许 AI 执行管理操作」** |
| `force_restart_service` | 强制重启（直接终止进程后启动），仅常规重启失败时使用。**需开启「允许 AI 执行管理操作」** |

**日志自动发现**：LaterCtl 不保存业务服务的运行日志，工具按服务目录扫描常见落点——目录名不区分大小写匹配 `log` / `logs`（含 `runtime`、`storage/logs`、`var/log`），文件匹配 `*.log` / `*.out` / `*.err` / `*.trace` 及 `*.log.2026-12-30`、`*.log.1.gz` 等轮转文件；跳过 `vendor`、`node_modules`、`.git`、`cache` 等目录，扫描深度 3 层。Go 项目经共享脚本启动时输出固定落在 `logs/app.log`。

**代码检索边界**：仅检索常见代码 / 配置扩展名（`.go` `.php` `.js` `.ts` `.py` `.yaml` `.sql` 等）及 `Makefile`、`Dockerfile`、`go.mod` 等文件；**不会读取 `.env`、`.env.*`、`*.pem`、`*.key`、`id_rsa` 等敏感文件**，跳过 `vendor`、`node_modules`、`.git`、`storage`、`runtime`、`logs` 等目录及二进制文件；`file` 参数只接受服务目录内的相对路径，拒绝路径穿越与符号链接逃逸。

**管理操作**：重启 / 启动 / 停止 / 更新代码等会改变服务运行状态的工具默认**不暴露**，需在弹窗「访问控制」中开启「允许 AI 执行管理操作」；开启后 AI 在执行前会先向用户确认。**强杀（kill）与删除不通过 MCP 暴露**，仍需在网页端操作。

**安全**：MCP 未启用时接口一律拒绝访问。令牌校验默认关闭（公司内网凭地址即可访问），可在弹窗中开启「需要访问令牌」，开启后请求必须携带 Bearer 令牌（存于 `ctl_config`，只在生成时显示一次）；`file` 参数只接受 `list_service_logs` 返回的相对路径，并校验解析后仍位于服务目录内；日志中的 `password` / `token` / `Authorization` 等字段会自动脱敏；每个来源 IP 每分钟最多 60 次请求。

</details>

> [!NOTE]
> MCP 端点为无状态 Streamable HTTP，仅接受 `POST`（不提供 SSE 长连接）；支持协议版本 `2025-03-26` 与 `2025-06-18`。

## 🧰 故障排查

> [!WARNING]
> **GitLab 显示 200 但没更新 / 没通知**：多为分支不匹配 / 重复提交被跳过 —— 在 GitLab Webhook 请求记录看响应 body 的 `reason`，确认 推送分支 = 配置分支 = 目录当前检出分支。

- **服务启动超时**：启动后只轮询端口约 3 秒，慢启动服务可能误报，稍后手动重启即可
- **停止超时**：停止命令执行后端口仍占用会自动按端口强制终止兜底（如 EasySwoole 缺 pid 文件时 `server stop` 退出码仍为 0 的场景）
- **内网 / 其他机器无法访问**：确认 `server.host` 为 `0.0.0.0` 并放行端口
- **数据库连不上**：首次启动会进初始化页面；或在 `dev.yml` / `config.yml` 修正 `database.default`

<details>
<summary>📋 常用 API（点击展开）</summary>

统一响应：HTTP 200 + `{"code":0,"msg":"success","data":...}`；失败 `code` 非 0（1001 参数错误 … 1008 权限不足）。

```bash
# 服务 CRUD
GET  /api/v1/service/all | findById/:id | findByName/:key
POST /api/v1/service/add | update | delete/:id

# 进程控制与批量
POST /api/v1/cmd/{start,stop,restart,force-restart,kill,update,force-update}/:id
POST /api/v1/batch/{operation,start-all,stop-all}

# 识别 / 日志 / 系统
GET  /api/v1/service/{dirs,detect,logs/:id}
POST /api/v1/service/script
GET  /api/v1/logs              # 操作日志（service_id/operation/status/page/page_size）
GET  /api/v1/system/info       # 主机 / 系统版本 / 启动时间 / 运行时长

# Webhook 与配置
POST /api/v1/webhook/service/:id/:token        # 接收 GitLab / GitHub push
POST /api/v1/webhook/service/:id/:token/test   # 模拟一次 push（绕过去重）
GET  /api/v1/settings
POST /api/v1/settings/{basic,database,notify,notify/test,templates}
```

</details>

<details>
<summary>🗄️ 数据表（点击展开）</summary>

- `ctl_service`：服务定义（名称、目录、端口、启停命令、`pre_restart_cmd`、`auto_restart`、`notify_enabled`、`notify_urls`、`webhook_token`、`webhook_branch`、软删除 `status`）
- `ctl_service_log`：操作日志（操作、状态、命令输出、耗时；1 秒批量落库）
- `ctl_config`：运行配置（app / server / notify / service_templates）

</details>

## 🚀 构建与部署

```bash
go build ./... && go vet ./... && go test ./...

go build -o later_ctl main.go   # 当前平台
./restart.sh                    # 构建 + 重启（已装 systemd 守护时走 systemctl restart；否则 nohup，-c dev.yml）

# 可选：systemd 守护（开机自启 + 崩溃拉起，模板见 deploy/laterctl.service）
cp deploy/laterctl.service /etc/systemd/system/laterctl.service
systemctl daemon-reload && systemctl enable --now laterctl
```

部署流程：功能分支提交 → PR 合并到 `main` → 服务器 `git fetch && git reset --hard origin/main && ./restart.sh`。**不要直接向服务器上传文件覆盖代码**。

> [!NOTE]
> systemd 单元用 `KillMode=process`，重启 LaterCtl 不会误杀它管理的业务进程；它只保证 LaterCtl 自身开机自启，业务进程重启后需手动 / 批量启动。

## 📄 许可证

MIT，详见 [LICENSE](LICENSE)。
