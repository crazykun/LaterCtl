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

func TestBuildFeishuCardForSingleService(t *testing.T) {
	data := prepareNotifyData(testBatchNotifyData(7, "www_91", "abc123"))
	payload, err := buildFeishuCard(data, "【测试环境】 www_91 更新成功", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"schema":"2.0"`,
		`"tag":"table"`,
		`"service":"**www_91**"`,
		`"port":80`,
		`"directory":"` + "`/data/wwwroot/www_91`" + `"`,
		`"default_url":"https://ops.example.com/?service_id=www_91"`,
	} {
		if !strings.Contains(string(payload), want) {
			t.Errorf("single service card missing %q: %s", want, payload)
		}
	}
	data.Status = "failed"
	data.Error = "启动失败"
	failedPayload, err := buildFeishuCard(data, "www_91 更新失败", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"template":"red"`, "失败摘要", "启动失败"} {
		if !strings.Contains(string(failedPayload), want) {
			t.Errorf("single service failure card missing %q: %s", want, failedPayload)
		}
	}
}

func TestBuildFeishuCardTemplateAndFields(t *testing.T) {
	data := prepareNotifyData(testBatchNotifyData(1, "www", "abc123"))
	hidden := false
	cfg := &config.NotifyConfig{
		FeishuTemplate: "📌 **附加说明**：{{.ServiceName}} · {{.ReleaseNotes}}",
		FeishuFields: config.FeishuFields{
			Repository: &hidden,
			Port:       &hidden,
			Directory:  &hidden,
			Operator:   &hidden,
			Time:       &hidden,
		},
	}
	payload, err := buildFeishuCard(data, "www 更新成功", nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	text := string(payload)
	for _, want := range []string{"📌 **附加说明**：www · 修复发布问题", "🌿 **分支**"} {
		if !strings.Contains(text, want) {
			t.Errorf("customized card missing %q: %s", want, text)
		}
	}
	for _, unwanted := range []string{"📦 **仓库**", `"name":"port"`, `"name":"directory"`, "👤 tester", "🕒"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("customized card should not contain %q: %s", unwanted, text)
		}
	}
}

func TestBuildFeishuBatchCardUsesCustomTemplate(t *testing.T) {
	data := prepareNotifyData(NotifyData{Services: []NotifyData{
		testBatchNotifyData(1, "www", "abc123"),
		testBatchNotifyData(2, "www_91", "abc123"),
	}})
	cfg := &config.NotifyConfig{FeishuTemplate: "附加 {{.ServiceCount}} 项：{{range .Services}}[{{.ServiceName}}]{{end}}"}
	payload, err := buildFeishuCard(data, "www / www_91 更新成功", nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(payload), "附加 2 项：[www][www_91]") {
		t.Fatalf("aggregate custom template not rendered: %s", payload)
	}
}

func TestBuildFeishuBatchCard(t *testing.T) {
	items := []NotifyData{
		testBatchNotifyData(1, "www", "abc123"),
		testBatchNotifyData(2, "www_91", "abc123"),
	}
	items[1].Status = "failed"
	items[1].Error = "重启失败"
	data := prepareNotifyData(NotifyData{Services: items})
	data.Time = "2026-12-29 11:10:57"
	mention := &NotifyUserMention{Author: "tester", FeishuID: "ou_test"}

	payload, err := buildFeishuCard(data, "www / www_91 更新失败", mention, nil)
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Card struct {
			Schema string `json:"schema"`
			Header struct {
				Template string `json:"template"`
			} `json:"header"`
			Body struct {
				Elements []map[string]interface{} `json:"elements"`
			} `json:"body"`
		} `json:"card"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Card.Schema != "2.0" || envelope.Card.Header.Template != "orange" {
		t.Fatalf("unexpected schema or partial failure color: %+v", envelope.Card)
	}
	if len(envelope.Card.Body.Elements) == 0 {
		t.Fatal("card has no body elements")
	}

	var table map[string]interface{}
	var buttons int
	for _, element := range envelope.Card.Body.Elements {
		if element["tag"] == "note" {
			t.Fatal("card JSON 2.0 does not support the legacy note component")
		}
		switch element["tag"] {
		case "table":
			table = element
		case "button":
			buttons++
		}
	}
	if table == nil {
		t.Fatal("structured card has no service table")
	}
	rows, _ := table["rows"].([]interface{})
	if len(rows) != 2 || buttons != 1 {
		t.Fatalf("table rows = %d, console buttons = %d", len(rows), buttons)
	}
	for _, want := range []string{"失败摘要", "重启失败", "ou_test", "2026-12-29 11:10:57"} {
		if !strings.Contains(string(payload), want) {
			t.Errorf("card missing %q: %s", want, payload)
		}
	}
}

func TestFeishuBatchCardFallsBackWhenRejected(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := calls.Add(1)
		var payload struct {
			Card struct {
				Schema string `json:"schema"`
			} `json:"card"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode payload: %v", err)
		}
		if call == 1 {
			if payload.Card.Schema != "2.0" {
				t.Errorf("first attempt schema = %q", payload.Card.Schema)
			}
			_, _ = w.Write([]byte(`{"code":19001,"msg":"unsupported card component"}`))
			return
		}
		if payload.Card.Schema != "" {
			t.Errorf("fallback must use legacy card, got schema %q", payload.Card.Schema)
		}
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer server.Close()

	items := []NotifyData{
		testBatchNotifyData(1, "www", "abc123"),
		testBatchNotifyData(2, "www_91", "abc123"),
	}
	data := prepareNotifyData(NotifyData{Services: items})
	err := NewNotifyService().sendFeishuCard(
		context.Background(),
		server.URL+"/open-apis/bot/v2/hook/test",
		data,
		"www / www_91 更新成功",
		"fallback body",
		time.Second,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("fallback send failed: %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("requests = %d, want structured attempt and fallback", got)
	}
}
