# Go 服务管理工具

基于 Go 构建的综合服务管理平台，提供基于 Web 的服务监控、控制和管理功能，具备实时健康检查和性能监控能力。

## ✨ 功能特性

### 🚀 服务管理

- **多服务控制**: 一键启动、停止、重启和终止服务
- **批量操作**: 同时管理多个服务
- **自动重启**: 服务故障时自动恢复
- **进程监控**: 实时进程状态和资源使用情况
- **端口管理**: 自动端口检测和冲突解决

## 📸 界面截图

![控制台](https://raw.githubusercontent.com/crazykun/go_service/main/static/img/image.png)
---

## 🚀 快速开始

### 环境要求

- Go 1.19+
- MySQL 5.7+ 或 MariaDB 10.3+
- Linux/macOS (支持 Windows)

### 安装步骤

1. **克隆仓库**

```bash
git clone https://github.com/crazykun/go_service.git
cd go_service
```

2. **安装依赖**

```bash
go mod download
```

3. **配置数据库**

```bash
# 创建数据库
mysql -u root -p -e "CREATE DATABASE later_ctl;"

# 导入数据库结构
mysql -u root -p later_ctl < db.sql
```

4. **配置应用**

```bash
# 编辑配置文件
cp config.yml.example config.yml
vim config.yml
```

5. **运行应用**

```bash
# 开发模式
go run main.go
```

```bash
# 生产构建
go build -o go_service main.go
./go_service
```

```bash
# 使用重启脚本
chmod +x restart.sh
./restart.sh
```

### Docker 部署

```bash
# 使用 Docker Compose
docker-compose up -d

# 或手动构建
docker build -t go-service .
docker run -p 10000:10000 go-service
```

## 📖 使用说明

### 首次启动初始化

如果启动时 MySQL 不可用或数据表尚未创建，程序不会退出，而是自动进入初始化模式：

1. 启动服务（如 `go run main.go`）
2. 浏览器打开 `http://127.0.0.1:10000`
3. 填写 MySQL 主机、端口、用户名、密码和数据库名（可先点击“测试连接”）
4. 点击“初始化并进入控制台”：自动创建数据库和数据表、将配置写回 `config.yml`，并直接切换到主控制台，无需重启

初始化接口仅在数据库未就绪时可用，初始化完成后自动关闭。

### 系统配置

访问 `http://127.0.0.1:10000/settings`（或主控制台右上角“配置”）可在线配置：

- **Webhook 机器人通知**：启用开关、机器人地址（飞书 / 钉钉 / 企业微信，自动识别渠道）、消息模板、发送超时，支持「发送测试消息」；保存后写回 `config.yml`。
- **通用启动脚本模板**：维护模板名称、启动 / 关闭 / 重启命令；添加或编辑服务时可点击「快速模板」一键填充命令。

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

### Web 界面

访问 Web 控制台: `http://localhost:10000`

### API 接口

#### 服务管理

```bash
# 添加新服务
curl -X POST http://localhost:10000/api/v1/services \
  -H "Content-Type: application/json" \
  -d '{
    "name": "my-app",
    "title": "我的应用",
    "dir": "/path/to/app",
    "cmd_start": "npm start",
    "port": 3000
  }'

# 获取所有服务
curl http://localhost:10000/api/v1/services

# 启动服务
curl -X POST http://localhost:10000/api/v1/operations/start/1

# 获取服务状态
curl http://localhost:10000/api/v1/operations/status/1
```


#### 批量操作

```bash
# 启动所有服务
curl -X POST http://localhost:10000/api/v1/batch/start-all

# 批量操作指定服务
curl -X POST http://localhost:10000/api/v1/batch/operation \
  -H "Content-Type: application/json" \
  -d '{
    "service_ids": [1, 2, 3],
    "operation": "restart"
  }'
```

完整的 API 文档请参考 [API_EXAMPLES.md](API_EXAMPLES.md)

### GitLab Webhook 自动部署

在 `config.yml` 中启用 Webhook：

```yaml
webhook:
  enabled: true
  secret_token: "your-secret-token" # 需与 GitLab Webhook 的 Secret token 一致
  branch: "dev"                     # 只允许触发的分支，留空时匹配服务目录当前检出分支
  timeout: 60s                      # git pull 超时时间
```

在 GitLab 项目 **Settings → Webhooks** 中配置：

- **URL**: `http://<服务管理工具地址>:10000/api/v1/webhook/gitlab/<service_id>`
- **Secret token**: 与 `webhook.secret_token` 一致
- **Trigger**: 勾选 **Push events**

收到 push 事件并通过 Token、分支校验后，会执行：

1. 在服务 `dir` 目录执行 `git pull --ff-only`
2. 服务正在运行则重启，未运行则启动
3. 操作结果写入 `ctl_service_log`（`operation = webhook_update`）

手动测试示例：

```bash
curl -X POST http://localhost:10000/api/v1/webhook/gitlab/1 \
  -H "Content-Type: application/json" \
  -H "X-Gitlab-Token: your-secret-token" \
  -d '{"object_kind":"push","ref":"refs/heads/dev","after":"abc123","project":{"name":"my-app"}}'
```

> 说明：Webhook 同步执行 `git pull` 与重启；仅处理 push 事件，默认只接受 `dev` 分支且要求服务目录当前检出分支也是 `dev`（修改 `webhook.branch` 可调整，留空表示匹配当前检出分支）。重复推送同一 commit 会按 SHA 跳过；失败时返回非 2xx 状态码便于 GitLab 识别。

### 消息通知（飞书 / 钉钉 / 企业微信）

Webhook 更新服务后会异步发送消息通知，在 `config.yml` 中配置：

```yaml
notify:
  enabled: true
  urls:
    - "https://open.feishu.cn/open-apis/bot/v2/hook/xxx"
    - "https://oapi.dingtalk.com/robot/send?access_token=xxx"
    - "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=xxx"
  template: "" # 留空使用内置默认模板
  ci_url_template: "" # CI地址模板，如 https://github.com/{{.ProjectPath}}/actions
  timeout: 5s
```

程序会根据机器人地址自动识别渠道并组装对应格式的消息，成功与失败使用不同颜色的标题：

- **飞书 / Lark**：`open.feishu.cn`、`open.larksuite.com` → 交互式卡片，成功为绿色标题、失败为红色标题
- **钉钉**：`oapi.dingtalk.com/robot/send` → Markdown 消息，成功 `✅` / 失败 `❌` 标题（如机器人开启关键词校验，请在模板中包含关键词）
- **企业微信**：`qyapi.weixin.qq.com/cgi-bin/webhook/send` → Markdown 消息，绿色 / 橙红色标题

默认消息包含：**任务编号**（链接到 CI 地址）、**发版说明**（最新提交说明）、服务、分支、操作、发布状态和时间。

- **任务编号**：默认取提交短 SHA，链接使用 `ci_url_template` 渲染；留空时根据 `project.web_url` 自动生成提交地址（GitHub 生成 `/commit/<sha>/checks`，GitLab 生成 `/-/commit/<sha>`）。`ci_url_template` 可用变量：`ProjectPath`、`ProjectUrl`、`CommitSha`、`CommitShort`、`TaskId`、`Branch`、`ServiceName`、`ServiceId`。
- **发版说明**：Webhook 执行 `git pull` 后通过 `git log -1` 获取的最新提交说明。

模板使用 Go `text/template` 语法，可用变量：`TaskId`、`TaskUrl`、`ProjectPath`、`ProjectUrl`、`ReleaseNotes`、`ServiceId`、`ServiceName`、`Ref`、`Branch`、`CommitSha`、`CommitShort`、`Action`、`ActionText`、`Status`、`StatusText`、`Updated`、`Error`、`Output`、`CommandOutput`、`Time`。示例：

```yaml
notify:
  enabled: true
  urls:
    - "https://open.feishu.cn/open-apis/bot/v2/hook/xxx"
  ci_url_template: "https://github.com/{{.ProjectPath}}/actions"
  template: |
    任务编号: {{if .TaskUrl}}[{{.TaskId}}]({{.TaskUrl}}){{else}}{{.TaskId}}{{end}}
    发版说明: {{.ReleaseNotes}}
    服务: {{.ServiceName}} (ID: {{.ServiceId}})
    分支: {{.Branch}}
    操作: {{.ActionText}}
    发布状态: {{.StatusText}}
    时间: {{.Time}}
```

更新成功和失败（拉取代码失败、重启/启动失败）都会发送通知；分支不匹配、重复推送等忽略事件不发送。

## ⚙️ 配置说明

### 基础配置 (config.yml)

```
app:
  name: "go_service"
  mode: "debug"  # debug, release, test
  version: "1.0.0"

server:
  host: "127.0.0.1"
  port: "10000"
  read_timeout: "30s"
  write_timeout: "30s"

database:
  default:
    host: "127.0.0.1"
    port: 3306
    user: "root"
    pwd: "password"
    name: "later_ctl"

monitor:
  enabled: true
  check_interval: "30s"
  retention_days: 7

security:
  rate_limit_enabled: true
  rate_limit_rps: 100
  enable_auth: false
```

### 环境变量

```bash
export GIN_MODE=release
export DB_HOST=localhost
export DB_PORT=3306
export DB_USER=root
export DB_PASSWORD=password
export DB_NAME=later_ctl
```


## 🛠️ 开发指南

#### 项目结构

```html
go_service/
├── app/
│   ├── controller/     # HTTP 处理器
│   ├── service/        # 业务逻辑
│   ├── model/          # 数据模型
│   ├── middleware/     # HTTP 中间件
│   └── global/         # 全局配置
├── pkg/
│   ├── utils/          # 工具函数
│   └── pool/           # 连接池
├── static/             # 静态资源
├── template/           # HTML 模板
├── config.yml          # 配置文件
└── main.go            # 应用入口
```

#### 从源码构建

```bash
# 安装依赖
go mod tidy
```

```bash
# 运行测试
go test ./...
```

```bash
# 构建当前平台
go build -o go_service main.go
```

```bash
# 交叉编译 Linux 版本
GOOS=linux GOARCH=amd64 go build -o go_service-linux main.go
```

```bash
# 优化构建
go build -ldflags="-s -w" -o go_service main.go
```


#### 贡献代码

1. Fork 本仓库
2. 创建功能分支 (`git checkout -b feature/amazing-feature`)
3. 提交更改 (`git commit -m 'Add amazing feature')
4. 推送到分支 (`git push origin feature/amazing-feature`)
5. 创建 Pull Request


### 🐛 故障排查

#### 常见问题

**服务无法启动**

```bash
# 检查端口是否被占用
netstat -tulpn | grep :10000

# 查看日志
tail -f logs/app.log

# 验证配置
go run main.go --config-check
```

**数据库连接失败**

```bash
# 测试数据库连接
mysql -h localhost -u root -p later_ctl
```

## 📄 许可证

本项目采用 MIT 许可证 - 详见 [LICENSE](LICENSE) 文件。

## 🤝 技术支持

- **文档**: 查看我们的详细指南
- **问题反馈**: 在 [GitHub Issues](https://github.com/crazykun/go_service/issues) 报告 Bug
- **讨论交流**: 加入 [GitHub Discussions](https://github.com/crazykun/go_service/discussions)



⭐ **如果这个项目对您有帮助，请给个 Star！**
