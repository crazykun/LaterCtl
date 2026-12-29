package service

import (
	"encoding/json"
	"later_ctl/app/config"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testBatchNotifyData(serviceID int64, name, sha string) NotifyData {
	return NotifyData{
		ServiceId:    serviceID,
		ServiceName:  name,
		Port:         80,
		Dir:          "/data/wwwroot/" + name,
		Ref:          "refs/heads/dev",
		Branch:       "dev",
		CommitSha:    sha,
		CommitAuthor: "tester",
		ProjectPath:  "group/project",
		ProjectUrl:   "https://git.example.com/group/project",
		ConsoleUrl:   "https://ops.example.com/?service_id=" + name,
		ReleaseNotes: "修复发布问题",
		Status:       "success",
		Action:       "update",
	}
}

func TestNotifyBatcherCombinesSamePushAndBot(t *testing.T) {
	messages := make(chan string, 4)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var payload struct {
			Card struct {
				Header struct {
					Title struct {
						Content string `json:"content"`
					} `json:"title"`
				} `json:"header"`
				Elements []struct {
					Text struct {
						Content string `json:"content"`
					} `json:"text"`
				} `json:"elements"`
			} `json:"card"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode notification: %v", err)
		}
		if len(payload.Card.Elements) > 0 {
			messages <- payload.Card.Header.Title.Content + "\n" + payload.Card.Elements[0].Text.Content
		}
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer server.Close()

	oldConfig := config.GlobalConfig
	botURL := server.URL + "/open-apis/bot/v2/hook/test"
	config.GlobalConfig = &config.Config{Notify: config.NotifyConfig{
		Enabled: true,
		URLs:    []string{botURL},
		Timeout: time.Second,
	}}
	defer func() { config.GlobalConfig = oldConfig }()

	batcher := newNotifyBatcher(NewNotifyService())
	batchDelay := 20 * time.Millisecond
	batcher.batchDelay = &batchDelay
	batcher.Add(testBatchNotifyData(1, "www", "abc123"), "")
	batcher.Add(testBatchNotifyData(2, "www_91", "abc123"), botURL)

	select {
	case message := <-messages:
		for _, want := range []string{
			"www / www_91 更新成功",
			"全部成功（2 个项目）",
			"> 📦 **www** · ✅ 成功",
			"> 🔌 **端口**：80",
			"> 📁 **部署目录**：/data/wwwroot/www",
			"> 📦 **www_91** · ✅ 成功",
			"📄 **变更内容**：修复发布问题",
		} {
			if !strings.Contains(message, want) {
				t.Errorf("aggregate message missing %q:\n%s", want, message)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for aggregate notification")
	}
	time.Sleep(60 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("notification requests = %d, want 1", got)
	}
}

func TestNotifyBatcherDoesNotMixPushesOrBots(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer server.Close()

	oldConfig := config.GlobalConfig
	botURL := server.URL + "/open-apis/bot/v2/hook/test"
	config.GlobalConfig = &config.Config{Notify: config.NotifyConfig{
		Enabled: true,
		URLs:    []string{botURL},
		Timeout: time.Second,
	}}
	defer func() { config.GlobalConfig = oldConfig }()

	batcher := newNotifyBatcher(NewNotifyService())
	batchDelay := 20 * time.Millisecond
	batcher.batchDelay = &batchDelay
	batcher.Add(testBatchNotifyData(1, "www", "abc123"), "")
	batcher.Add(testBatchNotifyData(2, "www_91", "def456"), "")

	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("notification requests = %d, want 2", got)
	}
}

func TestRenderBatchNotifyTitleAndFooter(t *testing.T) {
	items := []NotifyData{
		testBatchNotifyData(1, "www", "abc123"),
		testBatchNotifyData(2, "www_91", "abc123"),
		testBatchNotifyData(3, "www_1102", "abc123"),
		testBatchNotifyData(4, "www_extra", "abc123"),
	}
	data := prepareNotifyData(NotifyData{Services: items})
	if title := batchNotifyTitle(data); title != "www / www_91 / www_1102 等 4 个项目更新成功" {
		t.Fatalf("title = %q", title)
	}
	body, err := renderNotifyMessage("", data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "> 📦 **www_extra** · ✅ 成功") {
		t.Fatalf("fourth project missing from body:\n%s", body)
	}
	if got := strings.Count(body, "服务管理"); got != 1 {
		t.Fatalf("console link count = %d, want 1:\n%s", got, body)
	}
	consoleIndex := strings.LastIndex(body, "🔗 **服务管理**")
	operatorIndex := strings.LastIndex(body, "👤 **操作人**")
	timeIndex := strings.LastIndex(body, "🕒 **时间**")
	if consoleIndex < 0 || operatorIndex <= consoleIndex || timeIndex <= operatorIndex {
		t.Fatalf("footer order should be console, operator, time:\n%s", body)
	}
	if strings.Contains(body, "> 🔗") {
		t.Fatalf("project blocks must not repeat console links:\n%s", body)
	}
}

func TestRenderBatchNotifyMessagePartialFailure(t *testing.T) {
	items := []NotifyData{
		testBatchNotifyData(1, "www", "abc123"),
		testBatchNotifyData(2, "www_91", "abc123"),
	}
	items[1].Status = "failed"
	items[1].ReleaseNotes = "另一个变更"
	items[1].Error = "重启失败"

	data := prepareNotifyData(NotifyData{Services: items})
	if title := renderNotifyTitle("", data); title != "www / www_91 更新失败（1 个失败）" {
		t.Fatalf("title = %q", title)
	}
	customTitle := "【测试环境】 " + defaultNotifyTitleTemplate
	if title := renderNotifyTitle(customTitle, data); title != "【测试环境】 www / www_91 更新失败" {
		t.Fatalf("custom title = %q", title)
	}
	body, err := renderNotifyMessage("旧的单项目正文 {{.ServiceName}}", data)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"❌ **发布状态**：1 个成功，1 个失败",
		"各项目变更内容见下方项目明细",
		"> 📄 **变更内容**：另一个变更",
		"> ⚠️ **错误信息**：重启失败",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q:\n%s", want, body)
		}
	}
}
