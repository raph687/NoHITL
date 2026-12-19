package types

type PromptKind string

const (
	KindStandard PromptKind = "standard"
	KindSwarm    PromptKind = "swarm"
)

type Decision string

const (
	DecisionSafe   Decision = "SAFE"
	DecisionReview Decision = "REVIEW"
)

type Source string

const (
	SourceFailSafe    Source = "FAIL_SAFE"
	SourceProtected   Source = "PROTECTED"
	SourceLocalReview Source = "LOCAL_REVIEW"
	SourceLocalSafe   Source = "LOCAL_SAFE"
	SourceCacheHit    Source = "CACHE_HIT"
	SourceCodexAI     Source = "CODEX_AI"
	SourceFullAuto    Source = "FULL_AUTO"
)

type Pane struct {
	Target     string `json:"target"`
	ID         string `json:"id"`
	Title      string `json:"title"`
	WindowName string `json:"window_name"`
	SessionKey string `json:"session_key,omitempty"`
}

type Prompt struct {
	Pane            Pane       `json:"pane"`
	Target          string     `json:"target,omitempty"`
	Worker          string     `json:"worker"`
	Command         string     `json:"command"`
	RawCommand      string     `json:"raw_command,omitempty"`
	RawBlock        string     `json:"raw_block"`
	Fingerprint     string     `json:"fingerprint"`
	AmbiguousReason string     `json:"ambiguous_reason,omitempty"`
	Kind            PromptKind `json:"kind"`
	ApproveKeys     []string   `json:"approve_keys,omitempty"`
}

type Classification struct {
	Decision  Decision `json:"decision"`
	Source    Source   `json:"source"`
	Reason    string   `json:"reason"`
	AllowAuto bool     `json:"allow_auto"`
}

type AIConfig struct {
	Command    []string `json:"command"`
	Enabled    bool     `json:"enabled"`
	Model      string   `json:"model"`
	Provider   string   `json:"provider"`
	TimeoutSec int      `json:"timeout_sec"`
}

type CodexConfig struct {
	Command    string `json:"command"`
	Enabled    bool   `json:"enabled"`
	Model      string `json:"model,omitempty"`
	TimeoutSec int    `json:"timeout_sec"`
}

type ParserConfig struct {
	CommandPrefixes   []string `json:"command_prefixes"`
	PromptTriggers    []string `json:"prompt_triggers"`
	TruncationMarkers []string `json:"truncation_markers"`
	WorkerPatterns    []string `json:"worker_patterns"`
}

type TmuxConfig struct {
	ApproveKeys       []string `json:"approve_keys"`
	BeepOnHumanReview bool     `json:"beep_on_human_review"`
	CaptureLines      int      `json:"capture_lines"`
	PollIntervalSec   float64  `json:"poll_interval_sec"`
	RecheckBeforeSend bool     `json:"recheck_before_send"`
	Session           string   `json:"session"`
	SwarmApproveKeys  []string `json:"swarm_approve_keys"`
}

type TargetProfile struct {
	ApproveKeys       []string `json:"approve_keys,omitempty"`
	SwarmApproveKeys  []string `json:"swarm_approve_keys,omitempty"`
	EnableSwarm       bool     `json:"enable_swarm,omitempty"`
	UnwrapShell       bool     `json:"unwrap_shell,omitempty"`
	MultilineCommands bool     `json:"multiline_commands,omitempty"`
	ShellHeaders      []string `json:"shell_headers,omitempty"`
	NonShellHeaders   []string `json:"non_shell_headers,omitempty"`
	CommandBlockStart string   `json:"command_block_start,omitempty"`
	CommandBlockEnd   string   `json:"command_block_end,omitempty"`
	CommandPrefixes   []string `json:"command_prefixes,omitempty"`
	PromptTriggers    []string `json:"prompt_triggers,omitempty"`
	OptionPatterns    []string `json:"option_patterns,omitempty"`
	FooterPatterns    []string `json:"footer_patterns,omitempty"`
	WorkerPatterns    []string `json:"worker_patterns,omitempty"`
}

type Rules struct {
	AI                 AIConfig                 `json:"ai"`
	Codex              CodexConfig              `json:"codex"`
	InheritDefaultSafe *bool                    `json:"inherit_default_safe,omitempty"`
	Parser             ParserConfig             `json:"parser"`
	ProtectedPatterns  []string                 `json:"protected_patterns"`
	ReviewPatterns     []string                 `json:"review_patterns"`
	SafePatterns       []string                 `json:"safe_patterns"`
	Target             string                   `json:"target,omitempty"`
	Targets            map[string]TargetProfile `json:"targets,omitempty"`
	Tmux               TmuxConfig               `json:"tmux"`
}

type CacheEntry struct {
	Decision   Decision `json:"decision"`
	Reason     string   `json:"reason"`
	AnalyzedAt string   `json:"analyzed_at"`
	Model      string   `json:"model"`
}
