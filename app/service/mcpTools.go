package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"later_ctl/app/model"
	"later_ctl/pkg/utils"

	"gorm.io/gorm"
)

// MCP 只读工具：列出服务、查看状态、发现并读取各服务的运行日志。
// 所有工具按 service_id 或 service name 定位服务，日志文件只接受发现结果中的相对路径。

// MCPTools 封装 MCP 工具的数据库依赖
type MCPTools struct {
	db *gorm.DB
}

// NewMCPTools 创建工具集合
func NewMCPTools(db *gorm.DB) *MCPTools {
	return &MCPTools{db: db}
}

// service 按需创建 ServiceService，避免在无数据库的初始化模式下构造
func (t *MCPTools) service() *ServiceService {
	return NewServiceService(t.db)
}

// Definitions 返回工具定义列表（tools/list）
func (t *MCPTools) Definitions() []MCPToolDefinition {
	return []MCPToolDefinition{
		{
			Name:        "list_services",
			Description: "列出 LaterCtl 管理的全部服务（id、名称、端口、运行状态）。查询日志前先用它确认 service id 或 name。",
			InputSchema: map[string]interface{}{
				"type":       "object",
				"properties": map[string]interface{}{},
			},
			Handler: t.listServices,
		},
		{
			Name:        "get_service_status",
			Description: "查看单个服务的详细状态与最近操作日志（启动/停止/重启/更新等操作记录，不是运行日志）。",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"service": serviceRefSchema(),
					"limit":   intSchema("返回最近操作日志的条数，默认 10，最多 50"),
				},
				"required": []string{"service"},
			},
			Handler: t.getServiceStatus,
		},
		{
			Name:        "list_service_logs",
			Description: "自动发现某个服务目录下的运行日志文件（log/Log/logs 目录、*.log、*.out 及轮转文件），返回相对路径、大小和修改时间。",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"service": serviceRefSchema(),
				},
				"required": []string{"service"},
			},
			Handler: t.listServiceLogs,
		},
		{
			Name:        "read_service_log",
			Description: "读取某个服务运行日志的尾部内容（默认最后 200 行），支持关键字过滤。file 必须来自 list_service_logs 的返回结果。",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"service": serviceRefSchema(),
					"file":    stringSchema("日志文件相对路径（来自 list_service_logs），留空读取默认日志"),
					"lines":   intSchema("返回最后 N 行，默认 200，最多 2000"),
					"keyword": stringSchema("只返回包含该关键字的行"),
				},
				"required": []string{"service"},
			},
			Handler: t.readServiceLog,
		},
		{
			Name:        "search_service_code",
			Description: "在服务代码目录内全文搜索（正则）。返回匹配的文件、行号和该行内容，可再用 read_service_file 查看上下文。不会搜索 .env、密钥文件及 vendor/node_modules 等目录。",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"service":     serviceRefSchema(),
					"query":       stringSchema("搜索关键字或 Go 正则表达式"),
					"ignore_case": boolSchema("是否忽略大小写，默认 true"),
					"max_results": intSchema("最多返回的匹配数，默认 100，最多 200"),
				},
				"required": []string{"service", "query"},
			},
			Handler: t.searchServiceCode,
		},
		{
			Name:        "read_service_file",
			Description: "读取服务代码文件的一段内容（带行号）。file 必须来自 search_service_code 的返回结果；默认从第 1 行起读取 200 行。",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"service":    serviceRefSchema(),
					"file":       stringSchema("文件相对路径（来自 search_service_code）"),
					"start_line": intSchema("起始行号（从 1 开始），默认 1"),
					"lines":      intSchema("读取行数，默认 200，最多 400"),
				},
				"required": []string{"service", "file"},
			},
			Handler: t.readServiceFile,
		},
	}
}

// Call 执行工具；未知工具返回错误结果
func (t *MCPTools) Call(ctx context.Context, name string, args map[string]interface{}) *MCPToolResult {
	for _, def := range t.Definitions() {
		if def.Name == name {
			return def.Handler(args)
		}
	}
	return mcpErrorResult("未知工具: " + name)
}

// locateService 按 id 或 name 定位服务（仅未删除的记录）
func (t *MCPTools) locateService(ctx context.Context, ref string) (*model.ServiceModel, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, fmt.Errorf("请提供服务 id 或 name")
	}
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil && id > 0 {
		return t.service().GetServiceById(ctx, id)
	}
	return t.service().GetServiceByName(ctx, ref)
}

func (t *MCPTools) listServices(args map[string]interface{}) *MCPToolResult {
	ctx := context.Background()
	items, err := t.service().GetAllServicesWithStatus(ctx)
	if err != nil {
		return mcpErrorResult(err.Error())
	}
	type item struct {
		Id     int64  `json:"id"`
		Name   string `json:"name"`
		Title  string `json:"title"`
		Port   int64  `json:"port"`
		Status string `json:"status"`
		Pid    string `json:"pid,omitempty"`
		Dir    string `json:"dir"`
	}
	result := make([]item, 0, len(items))
	for _, s := range items {
		status := "stopped"
		if s.Status == 1 {
			status = "running"
		}
		result = append(result, item{Id: s.Id, Name: s.Name, Title: s.Title, Port: s.Port, Status: status, Pid: s.Pid, Dir: s.Dir})
	}
	return mcpJSONResult(result)
}

func (t *MCPTools) getServiceStatus(args map[string]interface{}) *MCPToolResult {
	ctx := context.Background()
	svc, err := t.locateService(ctx, serviceArg(args))
	if err != nil {
		return mcpErrorResult(err.Error())
	}
	limit := intArg(args, "limit", 10, 1, 50)
	var ops []model.ServiceLog
	if err := t.db.WithContext(ctx).Where("service_id = ?", svc.Id).
		Order("created_at DESC, id DESC").Limit(limit).Find(&ops).Error; err != nil {
		return mcpErrorResult("查询操作日志失败: " + err.Error())
	}

	port := strconv.FormatInt(svc.Port, 10)
	running, _ := utils.IsPortInUse(port)
	status := "stopped"
	if running {
		status = "running"
	}
	result := map[string]interface{}{
		"id":                svc.Id,
		"name":              svc.Name,
		"title":             svc.Title,
		"dir":               svc.Dir,
		"port":              svc.Port,
		"status":            status,
		"recent_operations": ops,
	}
	return mcpJSONResult(result)
}

func (t *MCPTools) listServiceLogs(args map[string]interface{}) *MCPToolResult {
	ref := serviceArg(args)
	svc, err := t.locateService(context.Background(), ref)
	if err != nil {
		return mcpErrorResult(err.Error())
	}
	files, err := DiscoverServiceLogs(context.Background(), svc.Dir)
	if err != nil {
		return mcpErrorResult(err.Error())
	}
	if len(files) == 0 {
		return mcpText(fmt.Sprintf("服务 %s 的目录 %s 下未发现日志文件。", svc.Name, svc.Dir))
	}
	return mcpJSONResult(map[string]interface{}{
		"service_id": svc.Id,
		"service":    svc.Name,
		"dir":        svc.Dir,
		"files":      files,
		"hint":       "read_service_log 的 file 参数使用上面的 path 值；留空读取默认日志。",
	})
}

func (t *MCPTools) readServiceLog(args map[string]interface{}) *MCPToolResult {
	ref := serviceArg(args)
	svc, err := t.locateService(context.Background(), ref)
	if err != nil {
		return mcpErrorResult(err.Error())
	}
	file, _ := args["file"].(string)
	info, absPath, err := ResolveServiceLogFile(context.Background(), svc.Dir, file)
	if err != nil {
		return mcpErrorResult(err.Error())
	}
	lines := intArg(args, "lines", logReadDefaultLines, 1, logReadMaxLines)
	keyword, _ := args["keyword"].(string)
	result, err := ReadServiceLogTail(absPath, lines, keyword)
	if err != nil {
		return mcpErrorResult(err.Error())
	}

	if len(result.Lines) == 0 {
		msg := fmt.Sprintf("日志 %s 中没有匹配的内容。", info.Path)
		if keyword != "" {
			msg = fmt.Sprintf("日志 %s 最近 %d 行中没有包含关键字 %q 的行。", info.Path, result.Scanned, keyword)
		}
		return mcpText(msg)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "# %s (服务 %s)\n", info.Path, svc.Name)
	fmt.Fprintf(&sb, "# 文件大小 %s，修改时间 %s，返回最后 %d 行", formatBytes(info.Size), info.ModTime.Format("2006-01-02 15:04:05"), len(result.Lines))
	if keyword != "" {
		fmt.Fprintf(&sb, "（关键字 %q，扫描 %d 行命中 %d 行）", keyword, result.Scanned, result.Matched)
	}
	if result.Truncated {
		sb.WriteString("；内容已截断，可减小 lines 或用 keyword 缩小范围")
	}
	sb.WriteString("\n\n")
	sb.WriteString(strings.Join(result.Lines, "\n"))
	return mcpText(sb.String())
}

func (t *MCPTools) searchServiceCode(args map[string]interface{}) *MCPToolResult {
	svc, err := t.locateService(context.Background(), serviceArg(args))
	if err != nil {
		return mcpErrorResult(err.Error())
	}
	query, _ := args["query"].(string)
	ignoreCase := true
	if v, ok := args["ignore_case"].(bool); ok {
		ignoreCase = v
	}
	result, err := SearchServiceCode(context.Background(), svc.Dir, query, ignoreCase, intArg(args, "max_results", 100, 1, codeSearchMaxResults))
	if err != nil {
		return mcpErrorResult(err.Error())
	}
	if len(result.Matches) == 0 {
		return mcpText(fmt.Sprintf("服务 %s 的代码中未找到匹配 %q 的内容（扫描 %d 个文件）。", svc.Name, result.Query, result.FilesScanned))
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "# 搜索 %q（服务 %s，扫描 %d 个文件，命中 %d 处", result.Query, svc.Name, result.FilesScanned, len(result.Matches))
	if result.Truncated {
		sb.WriteString("，结果已截断，可用更精确的关键字或 max_results 缩小范围")
	}
	sb.WriteString("）\n")
	// 按文件分组，便于模型连续阅读
	current := ""
	for _, m := range result.Matches {
		if m.File != current {
			current = m.File
			fmt.Fprintf(&sb, "\n## %s\n", m.File)
		}
		fmt.Fprintf(&sb, "%d: %s\n", m.Line, m.Text)
	}
	sb.WriteString("\n提示：用 read_service_file 并指定 file 与 start_line 查看完整上下文。")
	return mcpText(sb.String())
}

func (t *MCPTools) readServiceFile(args map[string]interface{}) *MCPToolResult {
	svc, err := t.locateService(context.Background(), serviceArg(args))
	if err != nil {
		return mcpErrorResult(err.Error())
	}
	file, _ := args["file"].(string)
	startLine := intArg(args, "start_line", 1, 1, 1<<30)
	result, err := ReadServiceCodeFile(svc.Dir, file, startLine, intArg(args, "lines", codeReadDefaultLines, 1, codeReadMaxLines))
	if err != nil {
		return mcpErrorResult(err.Error())
	}
	if len(result.Lines) == 0 {
		return mcpText(fmt.Sprintf("文件 %s 共 %d 行，起始行 %d 超出范围。", result.File, result.TotalLines, startLine))
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "# %s（服务 %s）第 %d-%d 行，共 %d 行", result.File, svc.Name, result.StartLine, result.EndLine, result.TotalLines)
	if result.EndLine < result.TotalLines {
		fmt.Fprintf(&sb, "；后续内容可用 start_line=%d 继续读取", result.EndLine+1)
	}
	sb.WriteString("\n\n")
	width := len(fmt.Sprintf("%d", result.EndLine))
	for i, line := range result.Lines {
		fmt.Fprintf(&sb, "%*d  %s\n", width, result.StartLine+i, line)
	}
	return mcpText(sb.String())
}

// boolSchema 布尔参数的 JSON Schema
func boolSchema(desc string) map[string]interface{} {
	return map[string]interface{}{"type": "boolean", "description": desc}
}

// serviceRefSchema service 参数的 JSON Schema：接受 id 或 name
func serviceRefSchema() map[string]interface{} {
	return map[string]interface{}{
		"type":        "string",
		"description": "服务 id 或英文标识 name（见 list_services）",
	}
}

func stringSchema(desc string) map[string]interface{} {
	return map[string]interface{}{"type": "string", "description": desc}
}

func intSchema(desc string) map[string]interface{} {
	return map[string]interface{}{"type": "integer", "description": desc}
}

// serviceArg 读取 service 参数，兼容模型传入数字 id 的情况
func serviceArg(args map[string]interface{}) string {
	switch v := args["service"].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatInt(int64(v), 10)
	}
	return ""
}

// intArg 读取整数参数并限制范围
func intArg(args map[string]interface{}, key string, def, min, max int) int {
	v, ok := args[key].(float64)
	if !ok {
		return def
	}
	n := int(v)
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

// formatBytes 把字节数格式化为可读大小
func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
