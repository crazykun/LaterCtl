package config

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// UpdateNotifyConfig 将消息通知配置写回配置文件并同步到内存配置
func UpdateNotifyConfig(cfg NotifyConfig) error {
	urls := make([]string, len(cfg.URLs))
	copy(urls, cfg.URLs)

	err := updateConfigFile(func(root *yaml.Node) error {
		doc := root.Content[0]
		notifyNode := ensureMappingChild(doc, "notify")

		setScalarChild(notifyNode, "enabled", strconv.FormatBool(cfg.Enabled), "!!bool")

		urlsNode := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		if len(urls) == 0 {
			urlsNode.Style = yaml.FlowStyle
		}
		for _, item := range urls {
			urlsNode.Content = append(urlsNode.Content, &yaml.Node{
				Kind:  yaml.ScalarNode,
				Tag:   "!!str",
				Value: item,
			})
		}
		setNodeChild(notifyNode, "urls", urlsNode)

		templateStyle := yaml.Style(0)
		if strings.Contains(cfg.Template, "\n") {
			templateStyle = yaml.LiteralStyle
		}
		setScalarChildWithStyle(notifyNode, "template", cfg.Template, "!!str", templateStyle)
		setScalarChild(notifyNode, "title_template", cfg.TitleTemplate, "!!str")
		setScalarChild(notifyNode, "ci_url_template", cfg.CIURLTemplate, "!!str")
		setScalarChild(notifyNode, "console_url", cfg.ConsoleURL, "!!str")
		setScalarChild(notifyNode, "timeout", cfg.Timeout.String(), "!!str")
		setScalarChild(notifyNode, "batch_delay", cfg.BatchDelay.String(), "!!str")
		feishuTemplateStyle := yaml.Style(0)
		if strings.Contains(cfg.FeishuTemplate, "\n") {
			feishuTemplateStyle = yaml.LiteralStyle
		}
		setScalarChildWithStyle(notifyNode, "feishu_template", cfg.FeishuTemplate, "!!str", feishuTemplateStyle)
		fieldsNode := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		setOptionalBoolChild(fieldsNode, "repository", cfg.FeishuFields.Repository)
		setOptionalBoolChild(fieldsNode, "branch", cfg.FeishuFields.Branch)
		setOptionalBoolChild(fieldsNode, "port", cfg.FeishuFields.Port)
		setOptionalBoolChild(fieldsNode, "directory", cfg.FeishuFields.Directory)
		setOptionalBoolChild(fieldsNode, "operator", cfg.FeishuFields.Operator)
		setOptionalBoolChild(fieldsNode, "time", cfg.FeishuFields.Time)
		setNodeChild(notifyNode, "feishu_fields", fieldsNode)
		return nil
	})
	if err != nil {
		return err
	}

	if GlobalConfig != nil {
		GlobalConfig.Notify = cfg
		GlobalConfig.Notify.URLs = urls
	}
	return nil
}

// UpdateBasicConfig 将应用与服务器配置写回配置文件并同步到内存配置
func UpdateBasicConfig(app AppConfig, server ServerConfig) error {
	err := updateConfigFile(func(root *yaml.Node) error {
		doc := root.Content[0]

		appNode := ensureMappingChild(doc, "app")
		setScalarChild(appNode, "name", app.Name, "!!str")
		setScalarChild(appNode, "mode", app.Mode, "!!str")
		setScalarChild(appNode, "version", app.Version, "!!str")
		setScalarChild(appNode, "environment", app.Environment, "!!str")
		setScalarChild(appNode, "default_repo", app.DefaultRepo, "!!str")

		serverNode := ensureMappingChild(doc, "server")
		setScalarChild(serverNode, "host", server.Host, "!!str")
		setScalarChild(serverNode, "port", server.Port, "!!str")
		setScalarChild(serverNode, "service_url", server.ServiceURL, "!!str")
		setScalarChild(serverNode, "read_timeout", server.ReadTimeout.String(), "!!str")
		setScalarChild(serverNode, "write_timeout", server.WriteTimeout.String(), "!!str")
		setScalarChild(serverNode, "idle_timeout", server.IdleTimeout.String(), "!!str")
		return nil
	})
	if err != nil {
		return err
	}

	if GlobalConfig != nil {
		GlobalConfig.App = app
		GlobalConfig.Server = server
	}
	return nil
}

// UpdateServiceTemplates 将通用启动脚本模板写回配置文件并同步到内存配置
func UpdateServiceTemplates(templates []ServiceTemplateConfig) error {
	copied := make([]ServiceTemplateConfig, len(templates))
	copy(copied, templates)

	err := updateConfigFile(func(root *yaml.Node) error {
		doc := root.Content[0]
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		if len(copied) == 0 {
			seq.Style = yaml.FlowStyle
		}
		for _, t := range copied {
			mapping := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			appendScalarNode(mapping, "name", t.Name, "!!str")
			appendScalarNode(mapping, "cmd_start", t.CmdStart, "!!str")
			appendScalarNode(mapping, "cmd_stop", t.CmdStop, "!!str")
			appendScalarNode(mapping, "cmd_restart", t.CmdRestart, "!!str")
			seq.Content = append(seq.Content, mapping)
		}
		setNodeChild(doc, "service_templates", seq)
		return nil
	})
	if err != nil {
		return err
	}

	if GlobalConfig != nil {
		GlobalConfig.ServiceTemplates = copied
	}
	return nil
}

// updateConfigFile 读取配置文件、应用修改并写回
func updateConfigFile(modify func(root *yaml.Node) error) error {
	path := configPath
	if path == "" {
		path = "config.yml"
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读取配置文件失败: %v", err)
	}

	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return fmt.Errorf("解析配置文件失败: %v", err)
	}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("配置文件格式错误")
	}

	if err := modify(&root); err != nil {
		return err
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&root); err != nil {
		return fmt.Errorf("生成配置文件内容失败: %v", err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("生成配置文件内容失败: %v", err)
	}

	if err := os.WriteFile(path, buf.Bytes(), 0644); err != nil {
		return fmt.Errorf("写入配置文件失败: %v", err)
	}
	return nil
}

// ensureMappingChild 找到或创建指定key的mapping节点
func ensureMappingChild(parent *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(parent.Content); i += 2 {
		if parent.Content[i].Value == key {
			child := parent.Content[i+1]
			if child.Kind != yaml.MappingNode {
				child.Kind = yaml.MappingNode
				child.Tag = "!!map"
				child.Value = ""
				child.Content = nil
			}
			return child
		}
	}

	keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
	valueNode := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	parent.Content = append(parent.Content, keyNode, valueNode)
	return valueNode
}

// setNodeChild 设置mapping节点下指定key的节点值
func setNodeChild(parent *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(parent.Content); i += 2 {
		if parent.Content[i].Value == key {
			old := parent.Content[i+1]
			value.HeadComment = old.HeadComment
			value.LineComment = old.LineComment
			parent.Content[i+1] = value
			return
		}
	}

	parent.Content = append(parent.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		value,
	)
}

// setScalarChild 设置mapping节点下指定key的标量值
func setOptionalBoolChild(parent *yaml.Node, key string, value *bool) {
	if value == nil {
		return
	}
	setScalarChild(parent, key, strconv.FormatBool(*value), "!!bool")
}

func setScalarChild(parent *yaml.Node, key, value, tag string) {
	style := yaml.Style(0)
	if tag == "!!str" && strings.Contains(value, "\n") {
		style = yaml.LiteralStyle
	}
	setScalarChildWithStyle(parent, key, value, tag, style)
}

func setScalarChildWithStyle(parent *yaml.Node, key, value, tag string, style yaml.Style) {
	for i := 0; i+1 < len(parent.Content); i += 2 {
		if parent.Content[i].Value == key {
			old := parent.Content[i+1]
			parent.Content[i+1] = &yaml.Node{
				Kind:        yaml.ScalarNode,
				Tag:         tag,
				Value:       value,
				Style:       style,
				HeadComment: old.HeadComment,
				LineComment: old.LineComment,
			}
			return
		}
	}

	parent.Content = append(parent.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value, Style: style},
	)
}

func appendScalarNode(parent *yaml.Node, key, value, tag string) {
	parent.Content = append(parent.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value},
	)
}
