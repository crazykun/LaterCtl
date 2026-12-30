package service

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

// 日志尾部读取：从文件末尾读取固定大小窗口，避免大文件全量加载；不依赖 shell tail。

const (
	logReadDefaultLines = 200       // 默认返回行数
	logReadMaxLines     = 2000      // 单次最多返回行数
	logReadMaxBytes     = 512 << 10 // 单次最多读取的字节数（512KB）
	logReadMaxLineRunes = 4000      // 单行超过该字符数时截断，防止超长行撑爆响应
)

// LogReadResult 日志读取结果
type LogReadResult struct {
	File      string   `json:"file"`      // 实际读取的文件（相对服务目录）
	Lines     []string `json:"lines"`     // 日志行，按文件顺序（旧→新）
	Truncated bool     `json:"truncated"` // 是否因行数/字节上限被截断
	Matched   int      `json:"matched"`   // 关键字过滤后命中的行数
	Scanned   int      `json:"scanned"`   // 实际扫描的行数
}

// ReadServiceLogTail 读取日志文件尾部：从末尾读取固定大小窗口，再按行切分并做关键字过滤
func ReadServiceLogTail(path string, lines int, keyword string) (*LogReadResult, error) {
	if lines <= 0 {
		lines = logReadDefaultLines
	}
	if lines > logReadMaxLines {
		lines = logReadMaxLines
	}
	keyword = strings.TrimSpace(keyword)

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("打开日志文件失败: %v", err)
	}
	defer f.Close()

	// 先从末尾读取固定大小窗口；关键字过滤时窗口逐倍扩大，直到找够或触及上限
	window := int64(logReadDefaultLines * 512)
	if window > logReadMaxBytes {
		window = logReadMaxBytes
	}
	if keyword != "" {
		window = logReadMaxBytes
	}
	if lines > logReadDefaultLines {
		window = logReadMaxBytes
	}

	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("读取日志文件失败: %v", err)
	}
	if window > size {
		window = size
	}
	if _, err := f.Seek(size-window, io.SeekStart); err != nil {
		return nil, fmt.Errorf("读取日志文件失败: %v", err)
	}

	raw := make([]byte, window)
	if _, err := io.ReadFull(f, raw); err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("读取日志文件失败: %v", err)
	}

	result := &LogReadResult{Lines: make([]string, 0, lines)}
	text := string(raw)
	// 窗口首行大概率被截断，除非正好从文件开头读
	if window < size {
		if idx := strings.IndexByte(text, '\n'); idx >= 0 {
			text = text[idx+1:]
		} else {
			text = ""
		}
	}
	scanned, matched := splitTailLines(text, keyword, lines, result)
	result.Scanned = scanned
	result.Matched = matched
	// 窗口未覆盖整个文件，或窗口内还有更多行没返回，都视为截断
	result.Truncated = window < size || scanned > len(result.Lines)
	return result, nil
}

// splitTailLines 按行切分并从尾部向前收集，保留最后 N 行（含关键字过滤），同时统计扫描/命中行数
func splitTailLines(text, keyword string, limit int, result *LogReadResult) (scanned, matched int) {
	all := strings.Split(text, "\n")
	// 文本以换行结尾时末尾会有一个空元素，跳过
	end := len(all)
	if end > 0 && all[end-1] == "" {
		end--
	}
	var kept []string
	for i := end - 1; i >= 0; i-- {
		line := all[i]
		scanned++
		if keyword != "" && !strings.Contains(line, keyword) {
			continue
		}
		matched++
		kept = append(kept, truncateLogLine(redactLogLine(line)))
		if len(kept) >= limit {
			// 凑够后再确认前面是否还有行，用于判断截断
			if i > 0 {
				scanned++
			}
			break
		}
	}
	// kept 为倒序，反转成文件顺序（旧→新）
	for i := len(kept) - 1; i >= 0; i-- {
		result.Lines = append(result.Lines, kept[i])
	}
	return scanned, matched
}

// sensitiveKeyPattern 匹配 key=value / "key": "value" / 'key' => 'value' 形式的敏感赋值（不区分大小写）。
// key 允许 PHP 的 $ 前缀、引号与数组下标包裹；赋值符单独捕获，由 redactSensitive 排除
// ==、===、>=、<= 等比较运算。值只匹配引号字符串或不含 ( $ 的简单 token。
var sensitiveKeyPattern = regexp.MustCompile(`(?i)(["']?\$?[\w.\-\[\]'"]*(?:authorization|access[_-]?key(?:[_-]?id|[_-]?secret)?|api[_-]?key|app[_-]?key|secret|password|passwd|pwd|token|credential|private[_-]?key|cookie)["']?\]?\s*)(=>|[:=])(\s*)("[^"]*"|'[^']*'|[^\s,;&)"'($]+)`)

// redactSensitive 把一行中真正的敏感赋值的值替换为 ***，保留比较运算与函数调用的原貌
func redactSensitive(line string) string {
	var sb strings.Builder
	last := 0
	for _, loc := range sensitiveKeyPattern.FindAllStringSubmatchIndex(line, -1) {
		opStart, opEnd := loc[4], loc[5]
		valueStart, valueEnd := loc[8], loc[9]
		// 比较运算不改写：赋值符前是 = ! < >（>=、<=、!=），或后面紧跟 =（==、===）
		if opStart > 0 && strings.ContainsRune("=!<>", rune(line[opStart-1])) {
			continue
		}
		if opEnd < len(line) && line[opEnd] == '=' {
			continue
		}
		// 裸 token 值后面紧跟 ( 说明是函数调用（如 Hash::make(...)），改写会破坏代码语义
		if line[valueStart] != '"' && line[valueStart] != '\'' && valueEnd < len(line) && line[valueEnd] == '(' {
			continue
		}
		sb.WriteString(line[last:valueStart])
		sb.WriteString("***")
		last = valueEnd
	}
	if last == 0 {
		return line
	}
	sb.WriteString(line[last:])
	return sb.String()
}

// definePattern 匹配 PHP define('SECRET_KEY', 'value') 常量定义
var definePattern = regexp.MustCompile(`(?i)(define\s*\(\s*["'][\w.-]*(?:secret|key|token|password|pwd)["']\s*,\s*)(["'][^"']*["'])`)

// bearerPattern 匹配裸露的 Bearer 令牌
var bearerPattern = regexp.MustCompile(`(?i)\b(Bearer)\s+([A-Za-z0-9._~+/=-]{8,})`)

// redactLogLine 对日志行中的敏感字段做轻量脱敏，避免 MCP 把令牌、密码原样返回给模型
func redactLogLine(line string) string {
	if !sensitiveKeyPattern.MatchString(line) && !bearerPattern.MatchString(line) && !definePattern.MatchString(line) {
		return line
	}
	// 先处理裸 Bearer 令牌：若先替换 Authorization: 头，会把 Bearer 关键字一并抹掉导致漏匹配
	line = bearerPattern.ReplaceAllString(line, "$1 ***")
	line = definePattern.ReplaceAllString(line, "$1***")
	line = redactSensitive(line)
	return line
}

// truncateLogLine 单行超过上限时截断，避免超长 JSON/堆栈撑爆响应
func truncateLogLine(line string) string {
	if utf8.RuneCountInString(line) <= logReadMaxLineRunes {
		return line
	}
	runes := []rune(line)
	return string(runes[:logReadMaxLineRunes]) + "...[truncated]"
}
