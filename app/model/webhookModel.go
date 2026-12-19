package model

// GitLabWebhookPayload GitLab Webhook 请求体（仅保留 push 事件所需字段）
type GitLabWebhookPayload struct {
	ObjectKind        string           `json:"object_kind"`
	EventName         string           `json:"event_name"`
	Ref               string           `json:"ref"`
	Before            string           `json:"before"`
	After             string           `json:"after"`
	CheckoutSha       string           `json:"checkout_sha"`
	TotalCommitsCount int              `json:"total_commits_count"`
	UserName          string           `json:"user_name"`
	UserUsername      string           `json:"user_username"`
	Project           GitLabProject    `json:"project"`
	Repository        GitLabRepository `json:"repository"`
}

// GitLabProject GitLab 项目信息
type GitLabProject struct {
	Id                int64  `json:"id"`
	Name              string `json:"name"`
	PathWithNamespace string `json:"path_with_namespace"`
	WebUrl            string `json:"web_url"`
	GitHttpUrl        string `json:"git_http_url"`
	GitSshUrl         string `json:"git_ssh_url"`
	DefaultBranch     string `json:"default_branch"`
}

// GitLabRepository GitLab 仓库信息
type GitLabRepository struct {
	Name string `json:"name"`
	Url  string `json:"url"`
}

// GitHubWebhookPayload GitHub Webhook 请求体（仅保留 push / ping 所需字段）
type GitHubWebhookPayload struct {
	Action     string            `json:"action"`
	Ref        string            `json:"ref"`
	Before     string            `json:"before"`
	After      string            `json:"after"`
	Repository GitHubRepository  `json:"repository"`
	HeadCommit *GitHubCommitInfo `json:"head_commit"`
	Zen        string            `json:"zen"`
	HookId     int64             `json:"hook_id"`
}

// GitHubRepository GitHub 仓库信息
type GitHubRepository struct {
	Id            int64  `json:"id"`
	Name          string `json:"name"`
	FullName      string `json:"full_name"`
	HtmlUrl       string `json:"html_url"`
	CloneUrl      string `json:"clone_url"`
	SshUrl        string `json:"ssh_url"`
	DefaultBranch string `json:"default_branch"`
}

// GitHubCommitInfo GitHub 提交信息
type GitHubCommitInfo struct {
	Id      string `json:"id"`
	Message string `json:"message"`
}

// WebhookResult Webhook 处理结果
type WebhookResult struct {
	ServiceId     int64  `json:"service_id"`
	ServiceName   string `json:"service_name,omitempty"`
	Ref           string `json:"ref,omitempty"`
	Branch        string `json:"branch,omitempty"`
	CommitSha     string `json:"commit_sha,omitempty"`
	CommitAuthor  string `json:"commit_author,omitempty"`
	ProjectPath   string `json:"project_path,omitempty"`
	ProjectUrl    string `json:"project_url,omitempty"`
	ReleaseNotes  string `json:"release_notes,omitempty"`
	Ignored       bool   `json:"ignored"`
	Reason        string `json:"reason,omitempty"`
	Updated       bool   `json:"updated"`
	Action        string `json:"action,omitempty"` // restart / start
	Output        string `json:"output,omitempty"`
	CommandOutput string `json:"command_output,omitempty"`
}
