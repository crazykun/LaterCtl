package service

import (
	"context"
	"encoding/json"
	"later_ctl/app/config"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDetectNotifyChannel(t *testing.T) {
	cases := []struct {
		url     string
		want    NotifyChannel
		wantErr bool
	}{
		{"https://open.feishu.cn/open-apis/bot/v2/hook/abc", NotifyChannelFeishu, false},
		{"https://open.larksuite.com/open-apis/bot/v2/hook/abc", NotifyChannelFeishu, false},
		{"https://oapi.dingtalk.com/robot/send?access_token=abc", NotifyChannelDingTalk, false},
		{"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc", NotifyChannelWeCom, false},
		{"http://127.0.0.1:8080/open-apis/bot/v2/hook/abc", NotifyChannelFeishu, false},
		{"https://example.com/unknown", "", true},
		{"ftp://open.feishu.cn/open-apis/bot/v2/hook/abc", "", true},
		{"not-a-url", "", true},
	}
	for _, c := range cases {
		got, err := detectNotifyChannel(c.url)
		if c.wantErr {
			if err == nil {
				t.Errorf("detectNotifyChannel(%q) expected error, got %q", c.url, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("detectNotifyChannel(%q) unexpected error: %v", c.url, err)
			continue
		}
		if got != c.want {
			t.Errorf("detectNotifyChannel(%q) = %q, want %q", c.url, got, c.want)
		}
	}
}

func TestRenderNotifyMessage(t *testing.T) {
	data := prepareNotifyData(NotifyData{
		ServiceId:    1,
		ServiceName:  "my-app",
		Port:         9507,
		Dir:          "/data/wwwroot/my-app",
		Branch:       "dev",
		CommitSha:    "abcdef1234567890",
		CommitAuthor: "张三",
		ProjectUrl:   "https://github.com/owner/repo",
		ConsoleUrl:   "http://192.0.2.10:10000/?service_id=1",
		ReleaseNotes: "修复登录问题",
		Action:       "restart",
		Status:       "success",
	})

	msg, err := renderNotifyMessage("", data)
	if err != nil {
		t.Fatalf("renderNotifyMessage failed: %v", err)
	}
	for _, want := range []string{
		"📦 **项目**：[my-app](https://github.com/owner/repo)",
		"🔌 **端口**：9507",
		"👤 **操作人**：张三",
		"📄 **变更内容**：修复登录问题",
		"📁 **部署目录**：/data/wwwroot/my-app",
		"✅ **发布状态**：成功",
		"🔗 **服务管理**：[打开控制台](http://192.0.2.10:10000/?service_id=1)",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("default message missing %q:\n%s", want, msg)
		}
	}
	for _, removed := range []string{"任务编号", "分支:", "(ID:", "⚙️ **操作**"} {
		if strings.Contains(msg, removed) {
			t.Errorf("default message should not contain %q:\n%s", removed, msg)
		}
	}

	if title := notifyTitle(data); title != "my-app 更新成功" {
		t.Fatalf("unexpected success title: %q", title)
	}
	failureData := data
	failureData.Status = "failed"
	failureData.StatusText = ""
	preparedFailure := prepareNotifyData(failureData)
	if title := notifyTitle(preparedFailure); title != "my-app 更新失败" {
		t.Fatalf("unexpected failure title: %q", title)
	}
	if title := renderNotifyTitle("", data); title != "my-app 更新成功" {
		t.Fatalf("default title template got %q", title)
	}
	if title := renderNotifyTitle("", preparedFailure); title != "my-app 更新失败" {
		t.Fatalf("default failure title template got %q", title)
	}
	if title := renderNotifyTitle("🚀 {{.ServiceName}} {{.StatusText}}", data); title != "🚀 my-app 成功" {
		t.Fatalf("custom title template got %q", title)
	}

	msg, err = renderNotifyMessage("服务={{.ServiceName}} 状态={{.StatusText}}", data)
	if err != nil {
		t.Fatalf("custom template failed: %v", err)
	}
	if msg != "服务=my-app 状态=成功" {
		t.Fatalf("unexpected custom template output: %q", msg)
	}

	if _, err := renderNotifyMessage("{{.ServiceName", data); err == nil {
		t.Fatal("expected error for invalid template")
	}
}

func TestBuildTaskURL(t *testing.T) {
	data := prepareNotifyData(NotifyData{
		ServiceName: "my-app",
		CommitSha:   "abcdef1234567890",
		ProjectPath: "owner/repo",
		ProjectUrl:  "https://github.com/owner/repo",
	})

	// 自定义模板
	url := buildTaskURL(data, "https://github.com/{{.ProjectPath}}/actions?branch={{.Branch}}")
	if url != "https://github.com/owner/repo/actions?branch=" {
		t.Fatalf("custom ci url = %q", url)
	}

	// GitHub 默认回退
	url = buildTaskURL(data, "")
	if url != "https://github.com/owner/repo/commit/abcdef1234567890/checks" {
		t.Fatalf("github fallback ci url = %q", url)
	}

	// GitLab 默认回退
	data.ProjectUrl = "https://gitlab.com/group/proj"
	url = buildTaskURL(data, "")
	if url != "https://gitlab.com/group/proj/-/commit/abcdef1234567890" {
		t.Fatalf("gitlab fallback ci url = %q", url)
	}

	// 无项目地址
	data.ProjectUrl = ""
	if url = buildTaskURL(data, ""); url != "" {
		t.Fatalf("expected empty ci url, got %q", url)
	}
}

func TestBuildServiceConsoleURL(t *testing.T) {
	cases := []struct {
		base      string
		serviceID int64
		want      string
	}{
		{"http://192.0.2.10:10000/", 1, "http://192.0.2.10:10000/?service_id=1"},
		{"http://192.0.2.10:10000", 2, "http://192.0.2.10:10000/?service_id=2"},
		{"https://ops.example.com/laterctl/", 3, "https://ops.example.com/laterctl/?service_id=3"},
		{"http://192.0.2.10:10000/", 0, "http://192.0.2.10:10000/"},
		{"", 1, ""},
		{"not-a-url", 1, ""},
	}
	for _, c := range cases {
		if got := buildServiceConsoleURL(c.base, c.serviceID); got != c.want {
			t.Errorf("buildServiceConsoleURL(%q, %d) = %q, want %q", c.base, c.serviceID, got, c.want)
		}
	}

	normalized, err := normalizeConsoleURL(" http://192.0.2.10:10000/ ")
	if err != nil || normalized != "http://192.0.2.10:10000" {
		t.Fatalf("normalizeConsoleURL = %q, err=%v", normalized, err)
	}
	if _, err := normalizeConsoleURL("ftp://192.0.2.10:10000"); err == nil {
		t.Fatal("expected invalid scheme error")
	}
}

func TestNotifyServiceSendChannels(t *testing.T) {
	var feishuCalls, dingtalkCalls, wecomCalls atomic.Int32

	feishuServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		feishuCalls.Add(1)
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("feishu decode: %v", err)
		}
		if body["msg_type"] != "interactive" {
			t.Errorf("feishu msg_type = %v", body["msg_type"])
		}
		card, _ := body["card"].(map[string]interface{})
		header, _ := card["header"].(map[string]interface{})
		if header["template"] != "green" {
			t.Errorf("feishu header template = %v", header["template"])
		}
		titleObj, _ := header["title"].(map[string]interface{})
		if !strings.Contains(titleObj["content"].(string), "demo-service 更新成功") {
			t.Errorf("feishu title = %v", titleObj["content"])
		}
		if card["schema"] != "2.0" {
			t.Errorf("feishu single service schema = %v", card["schema"])
		}
		cardBody, _ := card["body"].(map[string]interface{})
		elements, _ := cardBody["elements"].([]interface{})
		var table map[string]interface{}
		for _, raw := range elements {
			element, _ := raw.(map[string]interface{})
			if element["tag"] == "table" {
				table = element
			}
		}
		if table == nil {
			t.Fatal("feishu single service card has no service table")
		}
		rows, _ := table["rows"].([]interface{})
		if len(rows) != 1 {
			t.Fatalf("feishu single service rows = %d, want 1", len(rows))
		}
		rawPayload, _ := json.Marshal(body)
		if !strings.Contains(string(rawPayload), "demo-service") || !strings.Contains(string(rawPayload), "修复bug") {
			t.Errorf("feishu message missing content: %s", rawPayload)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"msg":"success"}`))
	}))
	defer feishuServer.Close()

	dingtalkServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dingtalkCalls.Add(1)
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("dingtalk decode: %v", err)
		}
		if body["msgtype"] != "markdown" {
			t.Errorf("dingtalk msgtype = %v", body["msgtype"])
		}
		md, _ := body["markdown"].(map[string]interface{})
		if !strings.Contains(md["title"].(string), "✅") ||
			!strings.Contains(md["text"].(string), "demo-service") {
			t.Errorf("dingtalk markdown invalid: %v", md)
		}
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer dingtalkServer.Close()

	wecomServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wecomCalls.Add(1)
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("wecom decode: %v", err)
		}
		if body["msgtype"] != "markdown" {
			t.Errorf("wecom msgtype = %v", body["msgtype"])
		}
		md, _ := body["markdown"].(map[string]interface{})
		content, _ := md["content"].(string)
		if !strings.Contains(content, `<font color="info">`) ||
			!strings.Contains(content, "demo-service") {
			t.Errorf("wecom markdown invalid: %v", md)
		}
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer wecomServer.Close()

	cfg := &config.NotifyConfig{
		Enabled: true,
		URLs: []string{
			feishuServer.URL + "/open-apis/bot/v2/hook/test",
			dingtalkServer.URL + "/robot/send?access_token=test",
			wecomServer.URL + "/cgi-bin/webhook/send?key=test",
		},
		CIURLTemplate: "https://github.com/{{.ProjectPath}}/actions",
		Timeout:       2 * time.Second,
	}

	errs := NewNotifyService().Send(context.Background(), NotifyData{
		ServiceId:    1,
		ServiceName:  "demo-service",
		Branch:       "dev",
		CommitSha:    "abcdef1234567890",
		ProjectPath:  "owner/repo",
		ProjectUrl:   "https://github.com/owner/repo",
		ReleaseNotes: "修复bug",
		Action:       "restart",
		Status:       "success",
	}, cfg)
	if len(errs) != 0 {
		t.Fatalf("Send returned errors: %v", errs)
	}
	if feishuCalls.Load() != 1 || dingtalkCalls.Load() != 1 || wecomCalls.Load() != 1 {
		t.Fatalf("unexpected call counts: feishu=%d dingtalk=%d wecom=%d",
			feishuCalls.Load(), dingtalkCalls.Load(), wecomCalls.Load())
	}
}

func TestBuildNotifyPayloadFailureColors(t *testing.T) {
	feishuPayload, err := buildNotifyPayload(NotifyChannelFeishu, "服务更新失败 - demo", "body", true)
	if err != nil {
		t.Fatal(err)
	}
	var feishu struct {
		Card struct {
			Header struct {
				Template string `json:"template"`
			} `json:"header"`
		} `json:"card"`
	}
	if err := json.Unmarshal(feishuPayload, &feishu); err != nil {
		t.Fatal(err)
	}
	if feishu.Card.Header.Template != "red" {
		t.Fatalf("feishu failure template = %q", feishu.Card.Header.Template)
	}

	dingPayload, err := buildNotifyPayload(NotifyChannelDingTalk, "服务更新失败 - demo", "body", true)
	if err != nil {
		t.Fatal(err)
	}
	var ding struct {
		Markdown struct {
			Title string `json:"title"`
		} `json:"markdown"`
	}
	if err := json.Unmarshal(dingPayload, &ding); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ding.Markdown.Title, "❌") {
		t.Fatalf("dingtalk failure title = %q", ding.Markdown.Title)
	}

	wecomPayload, err := buildNotifyPayload(NotifyChannelWeCom, "服务更新失败 - demo", "body", true)
	if err != nil {
		t.Fatal(err)
	}
	var wecom struct {
		Markdown struct {
			Content string `json:"content"`
		} `json:"markdown"`
	}
	if err := json.Unmarshal(wecomPayload, &wecom); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(wecom.Markdown.Content, `color="warning"`) || !strings.Contains(wecom.Markdown.Content, "❌") {
		t.Fatalf("wecom failure content = %q", wecom.Markdown.Content)
	}
}

func TestNotifyServiceSendErrors(t *testing.T) {
	badResponseServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":19001,"msg":"param invalid"}`))
	}))
	defer badResponseServer.Close()

	svc := NewNotifyService()
	data := NotifyData{ServiceName: "demo", Action: "restart", Status: "success"}

	// 飞书返回非0 code应视为失败
	errs := svc.Send(context.Background(), data, &config.NotifyConfig{
		Enabled: true,
		URLs:    []string{badResponseServer.URL + "/open-apis/bot/v2/hook/test"},
		Timeout: 2 * time.Second,
	})
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "飞书返回错误") {
		t.Fatalf("expected feishu business error, got: %v", errs)
	}

	// 未知渠道应返回错误
	errs = svc.Send(context.Background(), data, &config.NotifyConfig{
		Enabled: true,
		URLs:    []string{badResponseServer.URL + "/unknown"},
		Timeout: 2 * time.Second,
	})
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "无法识别的通知渠道") {
		t.Fatalf("expected unknown channel error, got: %v", errs)
	}
}

func TestParseNotifyUserMap(t *testing.T) {
	raw := "# 注释行\nzhangsan | 10001 | 138xxxx0000\nlisi | ou_abc123\n\nwangwu | | | wangwu_wecom"
	entries, err := ParseNotifyUserMap(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("期望 3 条映射, 实际 %d: %+v", len(entries), entries)
	}
	if entries[0].Author != "zhangsan" || entries[0].FeishuID != "10001" || entries[0].DingTalkMobile != "138xxxx0000" {
		t.Errorf("第一条解析结果不符合预期: %+v", entries[0])
	}
	if entries[2].WeComUserID != "wangwu_wecom" || entries[2].FeishuID != "" {
		t.Errorf("第三条解析结果不符合预期: %+v", entries[2])
	}
}

func TestParseNotifyUserMapInvalid(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"缺少Git用户名", "| 10001"},
		{"未填写任何@标识", "zhangsan"},
	}
	for _, c := range cases {
		if _, err := ParseNotifyUserMap(c.raw); err == nil {
			t.Errorf("%s: 期望返回错误, 实际通过", c.name)
		}
	}
}

func TestFindNotifyMention(t *testing.T) {
	entries := []NotifyUserMention{
		{Author: "zhangsan", FeishuID: "10001"},
		{Author: "lisi", DingTalkMobile: "138xxxx0000"},
	}
	if m := findNotifyMention(entries, "Zhangsan"); m == nil || m.FeishuID != "10001" {
		t.Errorf("大小写匹配失败: %+v", m)
	}
	if m := findNotifyMention(entries, " unknown "); m != nil {
		t.Errorf("未知作者不应匹配: %+v", m)
	}
	if m := findNotifyMention(entries, ""); m != nil {
		t.Errorf("空作者不应匹配: %+v", m)
	}
}

func TestApplyNotifyMention(t *testing.T) {
	mention := &NotifyUserMention{
		Author:         "zhangsan",
		FeishuID:       "10001",
		DingTalkMobile: "138xxxx0000",
		WeComUserID:    "zhangsan_wecom",
	}
	body := "👤 操作人：zhangsan\n📄 变更：fix"

	feishu := applyNotifyMention(body, mention, NotifyChannelFeishu)
	if !strings.Contains(feishu, "zhangsan <at id=10001></at>") || strings.Count(feishu, "\n") != strings.Count(body, "\n") {
		t.Errorf("飞书@渲染不符合预期: %s", feishu)
	}

	dingtalk := applyNotifyMention(body, mention, NotifyChannelDingTalk)
	if !strings.Contains(dingtalk, "zhangsan @138xxxx0000") {
		t.Errorf("钉钉@渲染不符合预期: %s", dingtalk)
	}

	wecom := applyNotifyMention(body, mention, NotifyChannelWeCom)
	if !strings.Contains(wecom, "zhangsan <@zhangsan_wecom>") {
		t.Errorf("企微@渲染不符合预期: %s", wecom)
	}

	fallback := applyNotifyMention("自定义模板，不含任何人名信息", mention, NotifyChannelFeishu)
	if !strings.HasSuffix(fallback, "\n👤 **操作人**：zhangsan <at id=10001></at>") {
		t.Errorf("无操作人行时应在末尾补一行操作人: %s", fallback)
	}

	// 作者名在更早的行出现时，@ 必须落在操作人行内
	multi := "📄 变更：zhangsan 提交\n👤 操作人：zhangsan\n🕒 时间：now"
	feishuMulti := applyNotifyMention(multi, mention, NotifyChannelFeishu)
	if !strings.Contains(feishuMulti, "操作人：zhangsan <at id=10001></at>") ||
		strings.Contains(feishuMulti, "zhangsan 提交 <at") ||
		strings.Count(feishuMulti, "\n") != strings.Count(multi, "\n") {
		t.Errorf("作者名提前出现时@应落在操作人行: %s", feishuMulti)
	}

	// 操作人行存在但没渲染作者名时，在该行尾附加
	dash := applyNotifyMention("👤 操作人：-\n📄 变更：fix", mention, NotifyChannelFeishu)
	if !strings.Contains(dash, "操作人：- <at id=10001></at>") {
		t.Errorf("操作人行无作者名时应在行尾附加@: %s", dash)
	}

	if got := applyNotifyMention(body, nil, NotifyChannelFeishu); got != body {
		t.Errorf("无映射时应保持原文: %s", got)
	}
}

func TestNotifyServiceSendWithMention(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode: %v", err)
		}
		card, _ := body["card"].(map[string]interface{})
		cardBody, _ := card["body"].(map[string]interface{})
		elements, _ := cardBody["elements"].([]interface{})
		foundMention := false
		for _, raw := range elements {
			element, _ := raw.(map[string]interface{})
			if text, _ := element["content"].(string); strings.Contains(text, "zhangsan <at id=10001></at>") {
				foundMention = true
			}
		}
		if !foundMention {
			rawPayload, _ := json.Marshal(body)
			t.Errorf("飞书消息缺少@标签: %s", rawPayload)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"msg":"success"}`))
	}))
	defer server.Close()

	errs := NewNotifyService().Send(context.Background(), NotifyData{
		ServiceName:  "demo-service",
		CommitAuthor: "zhangsan",
		Action:       "restart",
		Status:       "success",
	}, &config.NotifyConfig{
		Enabled: true,
		URLs:    []string{server.URL + "/open-apis/bot/v2/hook/test"},
		UserMap: "zhangsan | 10001",
		Timeout: 2 * time.Second,
	})
	if len(errs) != 0 {
		t.Fatalf("Send returned errors: %v", errs)
	}
}
