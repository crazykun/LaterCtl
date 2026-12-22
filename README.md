# LaterCtl 服务管理工具

基于 Go + Gin + GORM + Viper 的服务器进程管理控制台与 REST API：在网页上管理服务器上的长驻服务（进程），并通过 **Git 仓库 Webhook 在代码推送到指定分支后自动拉取代码、重启服务并发送机器人通知**。

- 默认访问地址：`http://127.0.0.1:10000`（默认监听 `0.0.0.0`）

## 核心功能

- **Git Webhook 自动部署**：GitLab / GitHub 仓库 push 到指定分支 → 自动 `git pull --ff-only` → 执行重启前置脚本 → 重启 / 启动服务 → 写操作日志 → 发机器人通知（详见下文）
- **服务管理**：添加 / 编辑 / 删除（软删除）服务；启动、停止、重启、强杀、更新代码、强制更新；支持批量操作、按状态筛选、搜索与 `?service_id=N` 深链定位
- **项目自动识别**：按目录识别 Go / EasySwoole / PHP-FPM 项目并填充命令与端口；Go 项目统一使用 LaterCtl 内置共享启动脚本（`scripts/go-start.sh`）
- **机器人通知**：自动识别飞书 / 钉钉 / 企业微信机器人；成功 / 失败不同颜色；支持消息模板、部署目录、服务管理链接，以及按提交人映射 **@ 到具体的人**
- **操作日志中心**：`/logs` 查看每次启停、更新、Webhook 部署的结果与完整命令输出
- **配置面板**：`/settings` 在线修改应用 / 服务地址 / 数据库 / 默认机器人 / 启动脚本模板，无需改文件
- **首次初始化页面**：数据库不可用或表不存在时自动进入初始化页，页面填 MySQL 信息后自动建库建表并进入控制台

## 快速开始

环境要求：Go 1.21+、MySQL 5.7+、Linux（端口 / 进程检测依赖 `netstat`、`kill`、`/proc`）

```bash
git clone https://github.com/crazykun/LaterCtl.git
cd LaterCtl

# 方式一：首次直接启动，进页面初始化数据库（http://127.0.0.1:10000）
go run .

# 方式二：手动建库导入后启动
mysql -u root -p -e "CREATE DATABASE later_ctl CHARACTER SET utf8mb4;"
mysql -u root -p later_ctl < db.sql

# 构建并后台重启（推荐）
./restart.sh
```

- 默认配置文件 `config.yml`（`-c` 指定）；服务器部署推荐用不纳入 Git 的 `dev.yml` 保存数据库等专属配置，`restart.sh` 会以 `-c dev.yml` 启动，`git pull` 不会覆盖
- 软件源地址、数据库连接等写入 `dev.yml` / `config.yml`；其余运行配置（应用、服务地址、通知、启动模板）存在数据库 `ctl_config` 表

## Git Webhook 自动部署（重点）

### 工作流程

```
git push（如 dev 分支）
   │
   ▼  GitLab / GitHub Webhook
POST /api/v1/webhook/service/<服务ID>/<webhook_token>
   │
   ├─ 校验 Token、解析 push 事件
   ├─ 分支校验：推送分支 == 服务配置的 Webhook 分支（默认 dev）
   ├─ 分支校验：服务目录当前检出分支 == 推送分支
   ├─ 去重：同一 commit SHA 只处理一次
   ├─ git pull --ff-only（仅快进合并）
   ├─ 执行「重启前置脚本」（如 go mod tidy / 编译脚本，可留空）
   ├─ 自动重启（开关打开时）：运行中 → 重启；未运行 → 启动
   ├─ 写操作日志（ctl_service_log，操作 = webhook_update）
   └─ 异步发送机器人通知（成功 / 失败都会发）
```

### 在 GitLab 配置

1. 编辑服务，弹窗中复制该服务的 **Webhook 地址**：
   `http://<服务地址>/api/v1/webhook/service/<服务ID>/<webhook_token>`
   （服务地址在 `/settings` 的「服务地址」配置，支持域名 / IP）
2. 进入 GitLab 项目 → **Settings → Webhooks**：
   - **URL**：粘贴上面的 Webhook 地址
   - **Secret token**：可选，填该服务的 `webhook_token`
   - **Trigger**：勾选 **Push events**（建议 All branches，由 LaterCtl 按服务分支过滤）
   - 内网自签证书 / HTTP 场景关闭 **SSL verification**
3. 保存后点 **Test → Push events**，或点编辑弹窗里的「测试」按钮模拟一次真实推送

GitHub 同理：Settings → Webhooks → Add webhook，Content type 选 `application/json`，Secret 可选填 `webhook_token`（校验 `X-Hub-Signature-256`），Trigger 勾 Just the push event。

### 服务上可配置的部署项

| 字段 | 说明 |
|---|---|
| Webhook 分支 | 只处理推送到该分支的事件（默认 `dev`）；且要求服务目录当前检出分支一致 |
| 更新代码后自动重启 | 开启：更新后自动重启 / 启动；关闭：只拉代码不动进程 |
| 重启前置脚本 `pre_restart_cmd` | 拉取代码后、重启前执行（单条简单命令，如 `go mod tidy`），失败则中止更新 |
| 更新后发送通知 + 通知 Webhook | 是否通知；通知地址留空则用 `/settings` 默认机器人 |
| Webhook Token | 每个服务自动生成，等同于部署权限，勿外泄 |

### 跳过规则与注意事项

- 非 push 事件、非分支推送（如 tag）、分支不匹配、目录检出分支不一致、重复 commit → **跳过本次更新（不更新、不通知）**
- 跳过或正常接收都返回 HTTP 200；**GitLab 显示 “Hook executed successfully: HTTP 200” 只代表请求被接收**，响应 body 里的 `ignored: true` + `reason` 才是跳过原因（可在 GitLab Webhook 请求记录里点开查看）
- 跳过事件不写操作日志、不发通知；失败（拉取 / 前置脚本 / 重启失败）会写操作日志并发失败通知
- GitLab 与推送分支相关的 webhook 是项目级的，项目里任何分支的 push 都会回调；由各服务的 Webhook 分支 / 前置校验过滤

### 其他更新方式

- **更新代码**：`git pull --ff-only`，是否重启由「更新代码后自动重启」决定，入口：列表「更新」按钮 / `POST /api/v1/cmd/update/:id`
- **强制更新**：`git checkout -f → git clean -f → git pull --ff-only → 前置脚本 → 重启`，会丢弃本地修改并删除未被 `.gitignore` 忽略的未跟踪文件；入口：更多 → 强制更新 / `POST /api/v1/cmd/force-update/:id`

## 机器人通知

Webhook 部署后异步发送到机器人，支持 **飞书 / 钉钉 / 企业微信**（按 URL 自动识别渠道，成功绿色 / 失败红色）：

- 通知地址优先级：服务自己的「通知 Webhook」→ `/settings` 的默认机器人
- 默认标题：`<服务名称> 更新成功` / `<服务名称> 更新失败`（可配 `title_template`）
- 默认正文：

```
📦 **项目**：<服务名 / 可点击项目链接>
🔌 **端口**：9507
👤 **操作人**：<最新提交人>
📄 **变更内容**：<提交说明；merge 提交会展开实际合入的提交，如 xxx（feature/xxx）>
📁 **部署目录**：/data/wwwroot/xxx
✅ **发布状态**：成功 / ❌ **发布状态**：失败（失败附错误信息）
🕒 **时间**：2026-12-21 10:09:10
🔗 **服务管理**：[打开控制台](<服务地址>/?service_id=<id>)
```

- **@ 提交人**：`/settings` → 默认机器人通知 →「@ 提交人映射」，每行一条：
  `Git用户名 | 飞书UserID/OpenID | 钉钉手机号 | 企微UserID`（后三列按需填写）。命中映射时，通知里「操作人」那一行会 @ 到对应的人（飞书 `<at id=xx>`、钉钉 `@手机号`、企微 `<@userid>`）；未匹配则保持纯文本
- 消息模板 / 标题模板可在 `/settings` 自定义（Go `text/template`），可用变量：`ServiceName`、`Port`、`Dir`、`ProjectUrl`、`ConsoleUrl`、`ProjectPath`、`ReleaseNotes`、`CommitAuthor`、`CommitSha`、`CommitShort`、`ServiceId`、`Ref`、`Branch`、`TaskId`、`TaskUrl`、`Action`、`ActionText`、`Status`、`StatusText`、`Updated`、`Error`、`Output`、`CommandOutput`、`Time`

## 项目自动识别与启动脚本

添加 / 编辑服务时按目录自动识别，也可点「识别命令」重新识别：

- **Go 项目**（有 `go.mod`）：`cmd_start` 指向 LaterCtl 共享启动脚本 `scripts/go-start.sh`（位于 LaterCtl 自身项目目录，启动时自动生成；**不再往业务项目里写 `start.sh`**）。脚本以「当前目录 = 业务项目目录」运行：先 `go mod tidy`（存在 `go.mod` 时），再在 `./logs/app.log` 后台启动可执行文件（按 `app` / `server` / `main` / `later_ctl` / `api` 顺序查找）
- **EasySwoole 项目**：自动选取 `/usr/local/php*/bin/php` 最高版本，填充 `easyswoole server start -d` / `server stop`；重启命令留空，由 LaterCtl 执行「停止 + 启动」
- **PHP-FPM 项目**：启动 / 停止 / 重启命令留空，更新代码只同步不重启；端口可留空（默认 80），多个 PHP-FPM 项目可共用 80 等端口
- 端口自动识别：EasySwoole 读 `dev.php`；go-zero 项目读 `etc/*.yaml` 的 `Port` / `ListenOn`
- 启动脚本模板在 `/settings` 维护，编辑服务时可点「快速模板」一键填充

## 常用 API

统一响应：HTTP 200 + `{"code":0,"msg":"success","data":...}`；失败 `code` 非 0（1001 参数错误 … 1008 权限不足）。

```bash
# 服务 CRUD
GET  /api/v1/service/all                  # 列表（含运行状态）
GET  /api/v1/service/findById/:id
POST /api/v1/service/add | /update        # JSON body（name/title/dir/port/cmd_start/cmd_stop/cmd_restart/...）
POST /api/v1/service/delete/:id

# 进程控制
POST /api/v1/cmd/{start,stop,restart,force-restart,kill}/:id
POST /api/v1/cmd/{update,force-update}/:id
POST /api/v1/batch/{operation,start-all,stop-all}
GET  /api/v1/service/{logs/:id,dirs,detect}   # 服务日志 / 目录浏览 / 项目识别
POST /api/v1/service/script               # 确保 Go 共享启动脚本并返回其路径

# Webhook 与通知
POST /api/v1/webhook/service/:id/:token        # 接收 GitLab / GitHub push
POST /api/v1/webhook/service/:id/:token/test   # 模拟一次 push（完整流程，绕过去重）

# 日志与配置
GET  /api/v1/logs                          # 操作日志（service_id/operation/status/page/page_size）
GET  /api/v1/settings                      # 全部配置
POST /api/v1/settings/{basic,database,notify,notify/test,templates}
```

## 配置与数据表

- `ctl_service`：服务定义（名称、目录、端口、启停命令、`pre_restart_cmd`、`auto_restart`、`notify_enabled`、`notify_urls`、`webhook_token`、`webhook_branch`、软删除 `status`）
- `ctl_service_log`：操作日志（操作、状态、命令输出、耗时）
- `ctl_config`：运行配置（app / server / notify / service_templates）
- 数据库连接保存在 `config.yml` 或未入库的 `dev.yml`

## 故障排查

- **GitLab 显示 200 但没更新 / 没通知**：多为分支不匹配 / 重复提交被跳过——在 GitLab Webhook 请求记录里看响应 body 的 `reason`；确认推送分支 == 服务 Webhook 分支 == 目录当前检出分支
- **服务启动超时**：启动后只轮询端口约 3 秒，慢启动服务可能误报，稍后手动重启即可
- **拉取冲突**：Webhook / 普通更新只做 `--ff-only`；本地有修改需手动处理，或使用「强制更新」（会丢弃本地修改）
- **内网 / 其他机器无法访问**：确认 `server.host` 为 `0.0.0.0` 并放行端口
- **数据库连不上**：首次启动会进入初始化页面；或在 `dev.yml` / `config.yml` 修正 `database.default`

## 构建与部署

```bash
go build ./...
go vet ./...
go test ./...

go build -o later_ctl main.go   # 当前平台
./restart.sh                    # 构建 + 重启（已装 systemd 守护时走 systemctl restart；否则 nohup 后台启动，-c dev.yml）

# 可选：systemd 守护（开机自启 + 崩溃拉起，模板见 deploy/laterctl.service）
cp deploy/laterctl.service /etc/systemd/system/laterctl.service
systemctl daemon-reload && systemctl enable --now laterctl
```

部署流程：功能分支提交 → PR 合并到 `main` → 服务器上 `git fetch && git reset --hard origin/main && ./restart.sh`（`git pull` 遇网络抖动可重试）。**不要直接向服务器上传文件覆盖代码**。

## 许可证

MIT，详见 [LICENSE](LICENSE)。
