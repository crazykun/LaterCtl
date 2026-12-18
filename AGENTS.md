# AGENTS.md

Guidance for agents working in this repository (`module go_service`).

## Project overview

A Go + Gin + GORM + Viper web console and REST API for managing local long-running processes/services: each service row in MySQL defines a working directory, port, and shell commands for start/stop/restart. Runtime state is inferred by checking whether the configured port is listening. Operation history is written to `service_log`.

Main directories:

- `main.go` → calls `app.RunHttp()` in `app/router.go`.
- `app/config/` — Viper YAML config loading, defaults, validation, hot reload (`config.yml`, `-c` flag).
- `app/global/` — startup wiring: `InitConfig()`, `InitDatabase()` (panics if MySQL is unreachable), `GetDefaultDb()`, `DatabaseClient` map.
- `app/middleware/` — Gin middleware: CORS, panic recovery (`ExceptErr`), `ServerContextHandler`, `Logger`, interceptor stub.
- `app/controller/` — HTTP handlers (`ServiceController`, `CmdController`, `BatchController`).
- `app/service/` — active business layer: `ServiceService` (CRUD/list), `CommandService` (process control commands, batch concurrency), `LogService` (async batched `service_log` writes).
- `app/model/` — GORM models (`ServiceModel` → table `service`, `ServiceLog` → `service_log`) and request/response structs.
- `app/common/` — response envelope and business error codes (`ErrCodeInvalidParam` 1001 … `ErrCodePermissionDenied` 1008).
- `app/logic/` — legacy duplicate logic layer; not imported anywhere. Put new business logic in `app/service/`, not here.
- `pkg/utils/utils.go` — port detection (`netstat`), process kill, port wait helpers, command validation, system stats.
- `template/index.html` — single Layui admin page (hardcoded `base_url = 'http://localhost:10000/api/v1/'`).
- `static/` — static assets; `db.sql` — MySQL schema (no AutoMigrate); `restart.sh` — build + nohup restart.

## Build / run / check

```bash
go run main.go                 # or: go run main.go -c config.yml (the flag is -c)
go build -o go_service main.go
go build ./...
go vet ./...
go test ./...                  # no test files exist yet
./restart.sh                   # builds, kills old binary, starts with nohup to logs/output.log
```

Run from the repository root: the app loads `config.yml`, `template/*`, and `./static` relative to CWD. MySQL must be running and `db.sql` imported before starting; startup panics if DB initialization fails.

## Architecture and conventions

- Request flow: `router.go` → controller → `app/service` → GORM model. Controllers bind JSON, parse ID params, call a service, and respond using helpers in `app/common/response.go`.
- Use `common.Success`, `common.Error`, `common.Paginate`, `common.HandleBusinessError`, and `common.NewBusinessError`/`common.WrapError`. Do not introduce the unused `SuccessResponse`/`ErrorResponse` variants in `errors.go` (they emit a differently shaped `message` field).
- Response envelope: HTTP 200 with `{"code":0,"msg":"success","data":...}`; errors use `code` 1 or business codes 1001-1008 and `msg`. JSON field names are snake_case (`cmd_start`, `cmd_stop`, `cmd_restart`, `health_check_url`, `service_ids`).
- Services/controllers are constructed with a `*gorm.DB` obtained from `global.GetDefaultDb()` (`database.default` config). Keep this constructor pattern.
- Config is read from `config.GlobalConfig` after `global.InitConfig()` parses `-c` (default `config.yml`) with Viper defaults. `config.yml` is tracked; `app.mode` only switches Gin to release mode, and the router currently ignores `server.host` (hardcodes `127.0.0.1`).
- Actual routes (source of truth is `app/router.go`):
  - `POST /api/v1/service/{add,update}`; `GET /api/v1/service/{all,findById/:id,findByName/:key}`; `POST /api/v1/service/delete/:id`
  - `POST /api/v1/cmd/{start,stop,restart,force-restart,kill}/:id`
  - `POST /api/v1/batch/{operation,start-all,stop-all}` (`BatchController.RestartAll` exists but is not registered)
- `template/index.html` supports `GET /` and serves the UI; keep API paths and JSON field names in sync with it and `app/router.go`.
- Services are considered running if their configured `port` is listening; status `0` = stopped, `1` = running. `ServiceService` guards DB writes with a `sync.RWMutex`; `CommandService` serializes operations with its own mutex (except batch goroutines, which call into the same methods).
- `LogService` starts a background goroutine in `NewLogService` that batches log rows to `service_log` every 5s / 50 entries. Note each `CommandService` creates its own `LogService`; the app has no graceful shutdown/Close call.

## Important gotchas

- **Linux-targeted process management**: `utils.getPortListFromSystem` shells out to `netstat -nptl` and `GetSystemStats` reads `/proc/*`; `syscall.SysProcAttr{Setpgid: true}` is Unix-only. On macOS the netstat flags/flags output differ, so status/pid/process detection and `Kill` may fail. Do not claim cross-platform Windows support despite README wording.
- **Command validation blocks its own bash branch**: `utils.ValidateCommand` rejects `[;&|><$\\]`, `rm|del|format`, and `../`; `CommandService.executeCommand` only uses `bash -c` when it sees `&&`, `||`, or `;` — which are already rejected. Commands requiring shell syntax will fail validation. `PATH` is restricted to `/usr/local/bin:/usr/bin:/bin`, and the default command timeout is 5s (constructors override via `SetCommandTimeout` if needed).
- `StartService` starts the process and then polls the port for only 3s; a slow-starting service returns a "启动超时" error even if the child eventually binds. Stop/force-restart have similar 3s/5s waits.
- `utils.Kill` looks up the PID from the port list and refuses PID 1 and the app's own PID; it sends `TERM`, waits 2s, then `KILL`.
- **Stale docs**: `README.md` and `API_EXAMPLES.md` describe older endpoints (`/api/v1/services`, `/api/v1/operations/...`, `/api/v1/batch/...` paths differ) and use `message` instead of `msg`. Also README mentions a `--config-check` flag that does not exist. Treat `app/router.go` and `app/common/response.go` as authoritative and update docs if you change routes/shapes.
- `middleware.Logger()` calls `c.Next()` and then `GetRawData()` (body already consumed by handlers → usually empty), and constructs a formatter without invoking it. Gin's own `LoggerWithFormatter` in `router.go` is what actually logs requests.
- `global.ServerContext` is a package-level `*gin.Context` overwritten per request and read by the unused `app/logic` package — do not use it for new code; pass `context.Context`/`*gin.Context` explicitly to avoid races.
- `ServiceService.ListServices` applies the `status` filter after pagination and reports the unfiltered `total`; keep this in mind if fixing filtering.
- `ServiceModel` JSON binding requires `name`, `dir`, `cmd_start`, `port`; DB has unique constraints on `name` and `port` and pre-checks for conflicts in the service layer.
- `.gitignore` excludes the built `go_service` binary and `logs/*` (keeps `.gitkeep`). `config.yml` is committed with a local development DB password placeholder.

## Documentation

- `README.md` — setup, deployment, configuration overview (note known stale sections above).
- `API_EXAMPLES.md` — example requests (endpoint paths largely outdated; verify against `app/router.go`).
- `db.sql` — authoritative schema for `service` and `service_log`.
