# LaterCtl 服务管理工具

基于 Go + Gin + GORM + Viper 的本地长驻进程 Web 控制台与 REST API。每个服务记录在 MySQL 的 `ctl_service` 表中，定义工作目录、端口和启动 / 关闭 / 重启命令；运行状态通过配置端口是否监听判断，操作日志写入 `ctl_service_log`，应用 / 服务器 / Webhook / 通知 / 启动模板等关键配置存入 `ctl_config` 配置表。

## ✨ 功能特性

- **服务管理**：添加、更新、删除、查询服务，支持启动、停止、重启、强制重启、强杀、更新代码、强制更新；删除采用软删除（仅将 `ctl_service.status` 置为 `0`，数据保留，列表与接口只查询 `status=1` 的服务）；每个项目可配置「更新代码后自动重启」与「重启前置脚本」（如 `./9507.sh`）
- **项目自动识别**：添加 / 编辑服务时可根据目录识别 Go、EasySwoole、PHP-FPM 项目，自动填充启动 / 停止 / 重启命令；Go 项目可自动生成 `start.sh`；PHP-FPM 项目命令可留空，更新代码时只拉取不重启
- **批量操作**：批量启动 / 停止 / 重启 / 强杀 / 更新代码多个服务；界面支持搜索、状态筛选、勾选批量操作和操作日志查看
- **端口状态检测**：通过端口监听判断运行状态，展示 PID 与进程名
- **首次初始化**：数据库不可用或数据表不存在时自动进入初始化页面，自动建库建表并写回配置，无需重启切换
- **GitLab Webhook 自动部署**：校验 Token 与分支，自动 `git pull --ff-only` 并重启 / 启动服务，支持重复提交去重
- **消息通知**：自动识别飞书 / 钉钉 / 企业微信机器人，支持消息模板、任务编号 CI 链接、发版说明，成功 / 失败使用不同颜色标题
- **配置面板**：`/settings` 页面在线修改基础配置、数据库、Webhook、机器人通知与启动脚本模板，关键配置写入数据库 `ctl_config` 表（数据库连接配置写入 `config.yml`）；添加 / 编辑服务时可一键应用模板
- **操作日志**：启动 / 停止 / 重启 / 强杀 / 更新代码 / Webhook 更新的结果与命令输出异步写入 `ctl_service_log`；支持访问 `/logs` 日志中心按服务、操作、状态筛选、分页查看和查看完整命令输出

## 🚀 快速开始

### 环境要求

- Go 1.21+（`go.mod` 指定 toolchain 1.22.6）
- MySQL 5.7+ 或 MariaDB 10.3+
- Linux（进程与端口检测依赖 `netstat`、`kill`、`/proc`，推荐在 Linux 部署）

### 安装步骤

1. **克隆仓库**

```bash
git clone https://github.com/crazykun/LaterCtl.git
cd LaterCtl
```

2. **准备数据库**

首次启动可直接运行，程序会进入初始化页面自动创建 `later_ctl` 数据库和 `ctl_service`、`ctl_service_log`、`ctl_config` 表；也可以手动导入：

```bash
mysql -u root -p -e "CREATE DATABASE later_ctl CHARACTER SET utf8mb4;"
mysql -u root -p later_ctl < db.sql
```

3. **配置应用**

本地默认使用 `config.yml`。服务器部署推荐使用不纳入 Git 的 `dev.yml` 保存服务器专属配置（`restart.sh` 会在 `dev.yml` 不存在时从 `config.yml` 复制一份，并以 `-c dev.yml` 启动；配置面板 / 初始化写入的数据库连接配置也会保存到 `dev.yml`），避免 `git pull` 覆盖已初始化配置。

4. **运行应用**

```bash
go mod tidy
go run .

# 或编译运行
go build -o later_ctl main.go
./later_ctl

# 或使用重启脚本
chmod +x restart.sh
./restart.sh
```

默认访问地址：`http://127.0.0.1:10000`（默认监听 `0.0.0.0`，可通过局域网 IP 访问）。

## 📖 使用说明

### 首次启动初始化

如果启动时 MySQL 不可用或数据表尚未创建，程序不会退出，而是自动进入初始化模式：

1. 启动服务（如 `go run .`）
2. 浏览器打开 `http://127.0.0.1:10000`
3. 填写 MySQL 主机、端口、用户名、密码和数据库名（可先点击“测试连接”）
4. 点击“初始化并进入控制台”：自动创建 `later_ctl` 数据库、`ctl_service` / `ctl_service_log` / `ctl_config` 表，将数据库连接配置写回 `config.yml`，并直接切换到主控制台，无需重启

初始化接口仅在数据库未就绪时可用，初始化完成后自动关闭。

### 系统配置

访问 `http://127.0.0.1:10000/settings`（或主控制台右上角“配置”）可直接在页面修改配置：

- 应用、服务器、Webhook、消息通知、启动脚本模板等关键配置保存在数据库 `ctl_config` 表中（表为空时首次启动会用 `config.yml` 当前值初始化）
- 数据库连接配置仍保存在 `config.yml` 中（用于启动时连接数据库）；初始化模式或数据库不可用时，配置面板会回退写入 `config.yml`
- 配置文件热加载时会重新应用数据库中的关键配置，避免被 `config.yml` 覆盖

- **基础配置**：应用名称、运行模式、版本、运行环境、默认仓库地址、监听地址与端口、服务地址、读 / 写 / 空闲超时（监听地址、端口、运行模式需重启生效；局域网访问可将监听地址设为 `0.0.0.0`；服务地址支持域名或 IP，用于生成 Webhook 地址，未带协议默认 `http`，未带端口时自动使用监听端口，留空使用浏览器当前访问地址；默认仓库填写 GitLab 仓库地址后，服务页面会用它生成 Webhook 设置示例链接）
- **数据库配置**：主机、端口、用户名、密码、数据库名；密码不回显，留空表示保持不变，可勾选「清空密码」；修改后需重启生效
- **默认机器人通知**：启用开关、消息标题模板、默认机器人地址（飞书 / 钉钉 / 企业微信，自动识别渠道）、服务管理访问地址、CI 地址模板、消息模板、发送超时，支持「发送测试消息」；单个项目配置的通知地址优先于这里的默认地址；标题模板和消息模板留空时会自动填充并展示默认模板，方便直接修改
- **通用启动脚本模板**：维护模板名称、启动 / 关闭 / 重启命令；添加或编辑服务时可点击「快速模板」一键填充
- **项目目录选择**：添加 / 编辑服务时可点击「选择目录」浏览服务器目录（默认根目录 `/data/wwwroot`），目录项会标记是否为 Git 仓库
- **项目 Webhook**：每个服务自动生成独立 Webhook 令牌与地址，支持复制；可配置允许分支与项目级通知机器人地址

默认内置模板：

| 模板 | 启动命令 | 关闭命令 | 重启命令 |
| --- | --- | --- | --- |
| EasySwoole | `php easyswoole start d` | `php easyswoole stop` | `php easyswoole restart` |
| Go 服务 | `./start.sh` | 留空（按端口停止） | 留空（停止后重新启动） |

Go 服务可在项目根目录提供 `start.sh`（需 `chmod +x start.sh`），例如：

```bash
#!/bin/bash
cd "$(dirname "$0")"
nohup ./your-app >> ./app.log 2>&1 &
```

模板保存在 `config.yml` 的 `service_templates` 中，可随时在配置页面或直接编辑配置文件调整。

### 项目 Webhook 自动部署（GitLab / GitHub）

Webhook 配置已从全局配置迁移到每个服务项目：

- 每个服务自动生成独立的 `webhook_token`，Webhook 地址为：  
  `<服务地址>/api/v1/webhook/service/<service_id>/<webhook_token>`（`服务地址` 由 `/settings` 的「服务地址」配置，可填写域名或 IP；留空则使用当前浏览器访问地址）
- 在服务列表「更多」菜单可复制 Webhook 地址；编辑服务弹窗中也可查看、复制地址，并附有 GitLab 配置说明：进入项目 `Settings → Webhooks`，URL 填上方地址，Trigger 勾选 `Push events`，分支填 `dev`，内网自签证书/HTTP 请关闭 `SSL verification`。在 `/settings` 的「默认仓库」配置 GitLab 仓库地址后，说明中会自动显示示例链接（仓库地址后拼接 `/-/hooks`）
- 服务列表和编辑弹窗的 Webhook 地址后面有「测试」按钮，可模拟 GitLab Push 事件触发一次完整流程（拉取代码、执行前置脚本、按配置重启、发通知），也支持直接调测试接口：`POST /api/v1/webhook/service/:id/:token/test`
- 每个服务可单独配置：
  - **Webhook 分支**：默认 `dev`，留空表示匹配服务目录当前检出分支
  - **通知 Webhook**：每行一个机器人地址，配置后该项目更新成功 / 失败会发送到这些地址（优先于系统默认机器人）
  - **更新代码后自动重启**：开启时更新后自动重启 / 启动服务；关闭时仅拉取代码，不重启
  - **重启前置脚本**：更新代码后、重启服务前执行（例如 `./9507.sh`），留空则不执行
- 服务列表可直接点击「更新」手动拉取最新代码（普通更新保持 `git pull --ff-only`）；是否自动重启由服务的「更新代码后自动重启」配置决定
- 编辑服务可勾选「更新后发送通知」；勾选后优先使用项目「通知Webhook」，留空时自动使用 `/settings` 中的系统默认机器人配置；取消勾选则该项目不发送通知
- 服务列表「强制更新」按钮会执行：`git checkout -f` → `git clean -f` → `git pull --ff-only` → 执行重启前置脚本 → 重启 / 启动服务（未配置启动命令时跳过重启）；界面有按钮说明和确认弹窗，会丢弃本地未提交修改并删除未被 `.gitignore` 忽略的未跟踪文件
- 选择项目目录时可根据文件自动识别项目类型；也可点击「识别命令」重新识别：
  - 中文名称 / 英文标识为空时，自动用项目目录名填充
  - 端口为空时自动提取并填入：EasySwoole 读取 `dev.php` 的 `MAIN_SERVER.PORT`；Go 项目检测 go-zero（`go.mod` 含 `go-zero`）并读取 `etc/*.yaml` 等配置中的 `Port` 或 `ListenOn`
  - **Go 项目**：识别 `go.mod`，自动填充 `./start.sh`；如 `start.sh` 不存在会自动生成通用启动脚本
  - **EasySwoole 项目**：识别 `easyswoole` 或 `composer.json`，自动选择 `/usr/local/php*/bin/php` 中版本最高的 PHP，并填充 `server start -d` / `server stop`；重启命令默认留空，由 LaterCtl 执行「停止 + 启动」
  - **PHP-FPM 项目**：识别 `index.php` / `public/index.php` 等 PHP 项目文件，启动 / 停止 / 重启命令留空；端口可留空，多个 PHP-FPM 项目也可共用 `80` 等端口；更新代码只同步代码，不重启进程
- 手动填写目录时也可使用「选择目录」按钮浏览服务器 `/data/wwwroot` 下的目录

GitHub 仓库配置 **Settings → Webhooks → Add webhook**：

- **Payload URL**: 复制项目 Webhook 地址
- **Content type**: `application/json`
- **Secret**: 可选；如填写请使用该服务的 `webhook_token`（会校验 `X-Hub-Signature-256`）
- **Trigger**: 勾选 **Just the push event**

GitLab 仓库配置 **Settings → Webhooks**：

- **URL**: 复制项目 Webhook 地址
- **Trigger**: 勾选 **Push events**

收到 push 事件并通过 Token、分支校验后：

1. 在服务 `dir` 目录执行 `git pull --ff-only`
2. 若配置了「重启前置脚本」，执行该脚本（如 `./9507.sh`）；失败则中止更新
3. 若服务开启「更新代码后自动重启」：运行中则重启，未运行则启动；未开启则仅更新代码
4. 操作结果写入 `ctl_service_log`（`operation = webhook_update`）
5. 异步发送成功 / 失败消息通知（项目通知 Webhook 优先，未配置则使用系统默认机器人配置）

手动测试示例：

```bash
# GitLab 风格 payload
curl -X POST http://localhost:10000/api/v1/webhook/service/1/<webhook_token> \
  -H "Content-Type: application/json" \
  -H "X-Gitlab-Token: <webhook_token>" \
  -d '{"object_kind":"push","ref":"refs/heads/dev","after":"abc123","project":{"name":"my-app"}}'

# GitHub 风格 payload
curl -X POST http://localhost:10000/api/v1/webhook/service/1/<webhook_token> \
  -H "Content-Type: application/json" \
  -H "X-GitHub-Event: push" \
  -d '{"ref":"refs/heads/dev","after":"abc123","repository":{"full_name":"owner/repo","html_url":"https://github.com/owner/repo"}}'
```

> 说明：默认只接受项目配置的分支且要求服务目录当前检出分支也一致。重复推送同一 commit 会按 SHA 跳过；失败时返回非 2xx 状态码便于平台识别。

### 消息通知（飞书 / 钉钉 / 企业微信）

Webhook 更新服务后会异步发送消息通知。默认机器人地址在 `/settings` 页面或 `config.yml` 中配置；单个项目可在编辑服务时单独配置通知 Webhook 地址（优先使用项目配置）：

```yaml
notify:
  enabled: true
  urls:
    - "https://open.feishu.cn/open-apis/bot/v2/hook/xxx"
    - "https://oapi.dingtalk.com/robot/send?access_token=xxx"
    - "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=xxx"
  title_template: "" # 消息标题模板，留空使用默认：<服务名称> 更新成功/失败
  template: "" # 消息模板，留空使用内置默认模板
  ci_url_template: "" # CI 地址模板，如 https://github.com/{{.ProjectPath}}/actions
  console_url: "" # 服务管理访问地址，如 http://192.0.2.10:10000/；留空时自动使用触发请求的访问地址
  timeout: 5s
```

程序根据机器人地址自动识别渠道并组装对应格式，成功与失败使用不同颜色标题：

- **飞书 / Lark**：`open.feishu.cn`、`open.larksuite.com` → 交互式卡片，成功绿色标题、失败红色标题
- **钉钉**：`oapi.dingtalk.com/robot/send` → Markdown 消息，成功 `✅` / 失败 `❌` 标题（如开启关键词校验，请在模板中包含关键词）
- **企业微信**：`qyapi.weixin.qq.com/cgi-bin/webhook/send` → Markdown 消息，绿色 / 橙红色标题

默认标题：`<服务名称> 更新成功` / `<服务名称> 更新失败`（无服务名时为「服务更新成功 / 失败」），可通过 `/settings` 的「消息标题模板」自定义，支持与消息模板相同的变量。

默认消息包含：**项目**（可点击跳转项目地址）与端口、**操作人**（最新 Git 提交人）、**变更内容**（发版说明）、**操作**与**发布状态**、时间、**服务管理**链接。

- **项目链接**：Webhook payload 的 `project.web_url` / `repository.html_url`
- **服务管理链接**：使用配置的 `notify.console_url`；留空时自动使用触发请求的访问地址（如 `http://192.0.2.10:10000/`），并附带 `?service_id=<id>`，打开控制台后自动按当前服务过滤定位
- **操作人**：Webhook 执行 `git pull` 后通过 `git log -1 --pretty=format:%an` 获取的最新提交人
- **变更内容**：普通提交取最新提交说明；merge 提交会提取合入分支及该分支实际变更提交，格式如 `接口参数防注入（feature/daily_20261202_订阅会员1.2）`

消息模板使用 Go `text/template` 语法，可用变量：`ServiceId`、`ServiceName`、`Port`、`ProjectPath`、`ProjectUrl`、`ConsoleUrl`、`ReleaseNotes`、`CommitAuthor`、`Ref`、`Branch`、`CommitSha`、`CommitShort`、`TaskId`、`TaskUrl`、`Action`、`ActionText`、`Status`、`StatusText`、`Updated`、`Error`、`Output`、`CommandOutput`、`Time`。示例：

```yaml
notify:
  enabled: true
  urls:
    - "https://open.feishu.cn/open-apis/bot/v2/hook/xxx"
  title_template: "{{if .ServiceName}}{{.ServiceName}} 更新{{else}}服务更新{{end}}{{if eq .Status \"failed\"}}失败{{else}}成功{{end}}"
  console_url: "http://192.0.2.10:10000/"
  template: |
    📦 **项目**：{{if .ProjectUrl}}[{{.ServiceName}}]({{.ProjectUrl}}){{else}}{{.ServiceName}}{{end}}
    🔌 **端口**：{{.Port}}
    👤 **操作人**：{{if .CommitAuthor}}{{.CommitAuthor}}{{else}}-{{end}}
    📄 **变更内容**：{{if .ReleaseNotes}}{{.ReleaseNotes}}{{else}}无{{end}}
    ⚙️ **操作**：{{.ActionText}}
    {{if eq .Status "failed"}}❌{{else}}✅{{end}} **发布状态**：{{.StatusText}}
    🕒 **时间**：{{.Time}}
    🔗 **服务管理**：{{if .ConsoleUrl}}[打开控制台]({{.ConsoleUrl}}){{else}}无{{end}}
```

更新成功和失败（拉取代码失败、重启 / 启动失败）都会发送通知；分支不匹配、重复推送等忽略事件不发送。

### API 接口

统一响应结构：HTTP 200 + `{"code":0,"msg":"success","data":...}`；业务失败时 `code` 非 0、`msg` 为错误信息（Webhook 接口失败时返回非 2xx 状态码）。

#### 服务管理

```bash
# 添加服务
curl -X POST http://localhost:10000/api/v1/service/add \
  -H "Content-Type: application/json" \
  -d '{
    "name": "my-app",
    "title": "我的应用",
    "dir": "/path/to/app",
    "cmd_start": "./start.sh",
    "cmd_stop": "",
    "cmd_restart": "",
    "port": 3000
  }'

# 查询所有服务（带运行状态）
curl http://localhost:10000/api/v1/service/all

# 按 ID / 名称查询
curl http://localhost:10000/api/v1/service/findById/1
curl http://localhost:10000/api/v1/service/findByName/my-app

# 更新服务
curl -X POST http://localhost:10000/api/v1/service/update \
  -H "Content-Type: application/json" \
  -d '{"id":1,"name":"my-app","dir":"/path/to/app","cmd_start":"./start.sh","port":3000}'

# 删除服务
curl -X POST http://localhost:10000/api/v1/service/delete/1
```

#### 服务操作与批量操作

```bash
# 单服务操作：start / stop / restart / force-restart / kill / update
# restart 时如果服务未运行，会直接执行启动
curl -X POST http://localhost:10000/api/v1/cmd/start/1
curl -X POST http://localhost:10000/api/v1/cmd/restart/1

# 更新代码；是否自动重启由服务的「更新代码后自动重启」配置决定
curl -X POST http://localhost:10000/api/v1/cmd/update/1

# 强制更新：checkout -f -> clean -f -> pull -> 前置脚本 -> 重启
curl -X POST http://localhost:10000/api/v1/cmd/force-update/1

# 批量操作（operation 支持 start / stop / restart / force_restart / kill / update）
curl -X POST http://localhost:10000/api/v1/batch/operation \
  -H "Content-Type: application/json" \
  -d '{"service_ids":[1,2],"operation":"restart"}'

curl -X POST http://localhost:10000/api/v1/batch/start-all
curl -X POST http://localhost:10000/api/v1/batch/stop-all

# 查看服务最近操作日志
curl http://localhost:10000/api/v1/service/logs/1?limit=30

# 全局操作日志（支持 service_id / operation / status / page / page_size）
curl "http://localhost:10000/api/v1/logs?page=1&page_size=20&operation=update_code&status=failed"
```

#### 系统配置 / 初始化 / Webhook

- `GET /api/v1/settings`：获取全部页面配置
- `GET /api/v1/settings/templates`：获取启动脚本模板
- `POST /api/v1/settings/basic`：保存应用与服务器配置
- `POST /api/v1/settings/database`：保存数据库配置
- `POST /api/v1/settings/notify`：保存默认通知机器人配置
- `POST /api/v1/settings/notify/test`：发送测试通知
- `POST /api/v1/settings/templates`：保存启动脚本模板
- `GET /api/v1/service/dirs?path=/data/wwwroot`：列出服务器目录用于选择项目目录
- `GET /api/v1/service/detect?path=/data/wwwroot/app`：识别项目类型和推荐命令
- `POST /api/v1/service/script`：为 Go 项目生成通用 `start.sh`
- `POST /api/v1/webhook/service/:id/:token`：接收项目 Webhook（兼容 GitLab / GitHub push 事件）
- `POST /api/v1/webhook/service/:id/:token/test`：模拟 GitLab Push 事件触发一次 Webhook 测试
- `GET /api/v1/init/status`：获取初始化配置（仅初始化模式可用）
- `POST /api/v1/init/test`：测试数据库连接（仅初始化模式可用）
- `POST /api/v1/init`：执行初始化并切换到主控制台（仅初始化模式可用）

## ⚙️ 配置示例

```yaml
app:
  name: later_ctl
  mode: debug
  version: 1.0.0
  environment: development
  default_repo: "" # 默认仓库地址（GitLab 仓库 URL）

server:
  host: 0.0.0.0 # 默认监听所有网卡
  port: 10000
  service_url: "" # 服务地址（域名或 IP，用于生成 Webhook 地址，如 192.0.2.10:10000 或 https://later.example.com）
  read_timeout: 30s
  write_timeout: 30s
  idle_timeout: 60s

database:
  default:
    host: 127.0.0.1
    port: 3306
    user: root
    pwd: "123456"
    name: later_ctl
    maxIdle: 10
    maxOpen: 100
    maxLifetime: 1h
    connMaxIdleTime: 10m

notify:
  enabled: false
  urls: []
  title_template: ""
  template: ""
  ci_url_template: ""
  console_url: ""
  timeout: 5s

service_templates:
  - name: EasySwoole
    cmd_start: "php easyswoole start d"
    cmd_stop: "php easyswoole stop"
    cmd_restart: "php easyswoole restart"
  - name: Go 服务
    cmd_start: "./start.sh"
    cmd_stop: ""
    cmd_restart: ""
```

## 🛠️ 开发指南

### 开发与部署流程

1. 在本地仓库修改代码，**不要直接 rsync / scp 覆盖服务器文件**
2. 本地验证：
   ```bash
   go build ./...
   go vet ./...
   go test ./...
   ```
3. 在功能分支提交并推送：
   ```bash
   git add -A
   git commit -m "feat/fix: ..."
   git push -u origin <feature-branch>
   ```
4. 创建并合并 PR：
   ```bash
   gh pr create --base main --head <feature-branch> --title "..." --body "..."
   gh pr merge <pr-number> --merge
   ```
5. 在测试服 dev2 拉取最新代码并重启 LaterCtl：
   ```bash
   cd /data/wwwroot/jilikun/LaterCtl
   git pull --ff-only origin main
   ./restart.sh
   ```
6. 需要时通过接口重启目标服务（例如服务 ID 为 1）：
   ```bash
   curl -X POST http://127.0.0.1:10000/api/v1/cmd/restart/1
   ```

说明：

- 服务器专属配置在未纳入 Git 的 `dev.yml` 中，`git pull` 不会覆盖
- `restart.sh` 会执行 `go mod tidy`、构建 `later_ctl`、杀旧进程并后台启动
- 每次部署后确认 `/api/v1/service/all` 状态，必要时重启对应服务

### 项目结构

```text
LaterCtl/
├── app/
│   ├── config/         # Viper 配置加载与配置写回
│   ├── controller/     # HTTP 处理器（服务、命令、批量、Webhook、配置、初始化）
│   ├── global/         # 全局配置与数据库连接
│   ├── middleware/     # 中间件（CORS、异常恢复、日志等）
│   ├── model/          # GORM 模型与请求/响应结构
│   ├── service/        # 业务逻辑（服务、命令、日志、Webhook、通知、初始化、配置）
│   └── logic/          # 旧版逻辑（未使用，新逻辑放 service）
├── pkg/utils/          # 端口/进程工具与命令校验
├── static/             # 静态资源
├── template/           # 页面模板（index / init / settings）
├── config.yml          # 配置文件
├── db.sql              # 数据库结构脚本
├── restart.sh          # 构建并后台重启脚本
└── main.go             # 应用入口
```

### 构建与检查

```bash
go mod tidy
go build ./...
go vet ./...
go test ./...

# 当前平台构建
go build -o later_ctl main.go

# 交叉编译 Linux amd64
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o later_ctl main.go

# 优化构建
go build -ldflags="-s -w" -o later_ctl main.go
```

## 🐛 故障排查

**服务无法启动**

- 检查 Linux 系统 `netstat`、`kill` 命令是否存在，服务目录是否有效
- 查看日志：`tail -f logs/output.log`
- 检查端口占用：`netstat -tulpn | grep :10000`
- 命令会校验危险字符（`; & | > < $ \`、`rm/del/format`、`../` 等），需要后台运行或复杂逻辑时请写成项目内启动脚本（如 `./start.sh`）并通过模板调用
- 默认命令超时为 5 秒，启动命令应在后台拉起进程后尽快返回

**数据库连接失败**

```bash
mysql -h 127.0.0.1 -u root -p later_ctl
```

确认 MySQL 已启动、`config.yml` 中 `database.default` 配置正确；若服务进入初始化页面，也可直接在页面填写连接信息自动创建数据库和数据表。

**局域网 / 其他机器无法访问**

确认 `config.yml` 中 `server.host` 已设置为 `0.0.0.0`（或对应内网 IP），并检查服务器防火墙 / 端口放行。

**项目 Webhook 未触发更新**

- 确认使用了服务列表 / 编辑弹窗中复制的最新 Webhook 地址（含正确的服务 ID 与 Token）
- 确认推送分支与服务配置的「Webhook 分支」一致，且服务目录当前检出分支也是该分支
- GitHub 如配置了 Webhook Secret，需与服务 `webhook_token` 保持一致
- 确认服务 `dir` 是干净的 Git 仓库、具备拉取权限，且没有本地冲突修改

## 📄 许可证

本项目采用 MIT 许可证 - 详见 [LICENSE](LICENSE) 文件。
