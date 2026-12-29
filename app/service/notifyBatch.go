package service

import (
	"context"
	"later_ctl/app/config"
	"log"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultNotifyBatchDelay = config.DefaultNotifyBatchDelay
	maxNotifyBatchDelay     = 60 * time.Second
)

type notifyBatchKey struct {
	CommitSHA   string
	Ref         string
	ProjectPath string
	ProjectURL  string
}

type notifyBatchTarget struct {
	config config.NotifyConfig
	items  []NotifyData
}

type notifyBatchGroup struct {
	generation uint64
	targets    map[string]*notifyBatchTarget
}

// notifyBatcher 按一次提交及通知机器人聚合服务更新结果，静默期结束后发送
// 定时器只负责通知，不占用 Webhook 请求上下文和服务更新锁。
type notifyBatcher struct {
	notifyService *NotifyService
	batchDelay    *time.Duration // 非 nil 时用于测试，正常运行读取后台通知配置

	mu     sync.Mutex
	groups map[notifyBatchKey]*notifyBatchGroup
}

func newNotifyBatcher(notifyService *NotifyService) *notifyBatcher {
	return &notifyBatcher{
		notifyService: notifyService,
		groups:        make(map[notifyBatchKey]*notifyBatchGroup),
	}
}

func (b *notifyBatcher) delay(configured time.Duration) time.Duration {
	if b.batchDelay != nil {
		return *b.batchDelay
	}
	if configured < 0 {
		return 0
	}
	if configured > maxNotifyBatchDelay {
		return maxNotifyBatchDelay
	}
	if configured == 0 && !config.GlobalConfig.Notify.BatchDelayExplicit {
		return defaultNotifyBatchDelay
	}
	return configured
}

func (b *notifyBatcher) Add(data NotifyData, serviceURLs string) {
	if b == nil || b.notifyService == nil || config.GlobalConfig == nil {
		return
	}
	if data.CommitSha == "" || len(data.Services) > 1 {
		b.notifyService.NotifyAsyncForService(data, serviceURLs)
		return
	}

	cfg := config.GlobalConfig.Notify
	if urls := parseNotifyURLs(serviceURLs); len(urls) > 0 {
		cfg.Enabled = true
		cfg.URLs = urls
	}
	if !cfg.Enabled || len(cfg.URLs) == 0 {
		return
	}
	cfg.URLs = append([]string(nil), cfg.URLs...)

	key := notifyBatchKey{
		CommitSHA:   data.CommitSha,
		Ref:         data.Ref,
		ProjectPath: data.ProjectPath,
		ProjectURL:  data.ProjectUrl,
	}
	targetKey := strings.Join(cfg.URLs, "\n")

	b.mu.Lock()
	group := b.groups[key]
	if group == nil {
		group = &notifyBatchGroup{targets: make(map[string]*notifyBatchTarget)}
		b.groups[key] = group
	}
	target := group.targets[targetKey]
	if target == nil {
		target = &notifyBatchTarget{config: cfg}
		group.targets[targetKey] = target
	}
	target.items = append(target.items, data)
	replaced := false
	for i := range target.items {
		if target.items[i].ServiceId == data.ServiceId {
			target.items[i] = data
			replaced = true
			break
		}
	}
	if !replaced {
		target.items = append(target.items, data)
	}

	group.generation++
	generation := group.generation
	time.AfterFunc(b.delay(cfg.BatchDelay), func() {
		b.flush(key, group, generation)
	})
	b.mu.Unlock()
}

func (b *notifyBatcher) flush(key notifyBatchKey, expected *notifyBatchGroup, generation uint64) {
	b.mu.Lock()
	group := b.groups[key]
	if group != expected || group.generation != generation {
		b.mu.Unlock()
		return
	}
	delete(b.groups, key)
	targets := make([]*notifyBatchTarget, 0, len(group.targets))
	for _, target := range group.targets {
		targets = append(targets, target)
	}
	b.mu.Unlock()

	for _, target := range targets {
		cfg := target.config
		items := append([]NotifyData(nil), target.items...)
		sort.Slice(items, func(i, j int) bool {
			if items[i].ServiceId == items[j].ServiceId {
				return items[i].ServiceName < items[j].ServiceName
			}
			return items[i].ServiceId < items[j].ServiceId
		})
		go func() {
			if len(items) == 1 {
				if errs := b.notifyService.Send(context.Background(), items[0], &cfg); len(errs) > 0 {
					log.Printf("消息通知发送完成，失败 %d/%d 条", len(errs), len(cfg.URLs))
				}
				return
			}
			data := prepareBatchNotifyData(NotifyData{Services: items})
			if errs := b.notifyService.Send(context.Background(), data, &cfg); len(errs) > 0 {
				log.Printf("聚合消息通知发送完成，失败 %d/%d 条", len(errs), len(cfg.URLs))
			}
		}()
	}
}
