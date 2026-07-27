package config

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func baseEnv() map[string]string {
	return map[string]string{
		"SLACK_BOT_TOKEN":   "xoxb-secret-bot",
		"SLACK_APP_TOKEN":   "xapp-secret-app",
		"SOURCE_CHANNEL_ID": "C0SRC",
		"TARGET_CHANNEL_ID": "C0DST",
		"ANTHROPIC_API_KEY": "sk-ant-secret",
	}
}

func TestLoadMissingRequired(t *testing.T) {
	m := baseEnv()
	delete(m, "SLACK_APP_TOKEN")
	delete(m, "TARGET_CHANNEL_ID")

	_, err := Load(env(m))
	if err == nil {
		t.Fatal("expected error for missing required vars")
	}
	for _, want := range []string{"SLACK_APP_TOKEN", "TARGET_CHANNEL_ID"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name missing var %s", err, want)
		}
	}
	if strings.Contains(err.Error(), "SLACK_BOT_TOKEN") {
		t.Errorf("error %q names a variable that was present", err)
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(baseEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LLMProvider != ProviderAnthropic {
		t.Errorf("LLMProvider = %q, want anthropic", cfg.LLMProvider)
	}
	if cfg.LLMModel != DefaultAnthropicModel {
		t.Errorf("LLMModel = %q, want %q", cfg.LLMModel, DefaultAnthropicModel)
	}
	if cfg.SummaryLanguage != DefaultSummaryLanguage {
		t.Errorf("SummaryLanguage = %q, want %q", cfg.SummaryLanguage, DefaultSummaryLanguage)
	}
	if cfg.LLMAPIKey != "sk-ant-secret" {
		t.Errorf("LLMAPIKey = %q, want conventional fallback value", cfg.LLMAPIKey)
	}
}

func TestLoadTrimsEnvValues(t *testing.T) {
	m := baseEnv()
	// Classic Kubernetes-secret-mount mistake: `echo C0SRC | base64` bakes in
	// a trailing newline that would otherwise pass the "not empty" check
	// but fail every downstream exact-string comparison against Slack
	// channel IDs, silently dropping all traffic.
	m["SOURCE_CHANNEL_ID"] = "C0SRC\n"

	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SourceChannel != "C0SRC" {
		t.Errorf("SourceChannel = %q, want trimmed %q", cfg.SourceChannel, "C0SRC")
	}
}

func TestLoadWhitespaceOnlyLLMAPIKeyFallsBackToAnthropic(t *testing.T) {
	m := baseEnv()
	m["LLM_API_KEY"] = "   \n"

	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LLMAPIKey != "sk-ant-secret" {
		t.Errorf("LLMAPIKey = %q, want whitespace-only LLM_API_KEY to be treated as unset and fall back to ANTHROPIC_API_KEY", cfg.LLMAPIKey)
	}
}

func TestLoadWhitespaceOnlyLLMAPIKeyFallsBackToOpenAI(t *testing.T) {
	m := baseEnv()
	delete(m, "ANTHROPIC_API_KEY")
	m["LLM_PROVIDER"] = "openai"
	m["OPENAI_API_KEY"] = "sk-oai-secret"
	m["LLM_API_KEY"] = "\t"

	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LLMAPIKey != "sk-oai-secret" {
		t.Errorf("LLMAPIKey = %q, want whitespace-only LLM_API_KEY to be treated as unset and fall back to OPENAI_API_KEY", cfg.LLMAPIKey)
	}
}

func TestLoadOpenAIProvider(t *testing.T) {
	m := baseEnv()
	delete(m, "ANTHROPIC_API_KEY")
	m["LLM_PROVIDER"] = "openai"
	m["OPENAI_API_KEY"] = "sk-oai-secret"

	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LLMProvider != ProviderOpenAI {
		t.Errorf("LLMProvider = %q, want openai", cfg.LLMProvider)
	}
	if cfg.LLMModel != DefaultOpenAIModel {
		t.Errorf("LLMModel = %q, want %q", cfg.LLMModel, DefaultOpenAIModel)
	}
	if cfg.LLMAPIKey != "sk-oai-secret" {
		t.Errorf("LLMAPIKey = %q, want OPENAI_API_KEY fallback", cfg.LLMAPIKey)
	}
}

func TestLoadLLMAPIKeyPrecedence(t *testing.T) {
	m := baseEnv()
	m["LLM_API_KEY"] = "generic-key"

	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LLMAPIKey != "generic-key" {
		t.Errorf("LLMAPIKey = %q, want LLM_API_KEY to take precedence", cfg.LLMAPIKey)
	}
}

func TestLoadInvalidProvider(t *testing.T) {
	m := baseEnv()
	m["LLM_PROVIDER"] = "gemini"

	_, err := Load(env(m))
	if err == nil {
		t.Fatal("expected error for invalid provider")
	}
	for _, want := range []string{"anthropic", "openai", "gemini"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %q", err, want)
		}
	}
}

func TestLoadMissingLLMKey(t *testing.T) {
	m := baseEnv()
	delete(m, "ANTHROPIC_API_KEY")
	m["LLM_PROVIDER"] = "openai"

	_, err := Load(env(m))
	if err == nil {
		t.Fatal("expected error for missing LLM key")
	}
	for _, want := range []string{"LLM_API_KEY", "OPENAI_API_KEY"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should name %s", err, want)
		}
	}
}

func TestLoadCustomModelAndBaseURL(t *testing.T) {
	m := baseEnv()
	m["LLM_MODEL"] = "claude-haiku-4-5-20251001"
	m["LLM_BASE_URL"] = "https://proxy.example.com/v1"

	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LLMModel != "claude-haiku-4-5-20251001" {
		t.Errorf("LLMModel = %q", cfg.LLMModel)
	}
	if cfg.LLMBaseURL != "https://proxy.example.com/v1" {
		t.Errorf("LLMBaseURL = %q", cfg.LLMBaseURL)
	}
}

func TestSystemPromptInline(t *testing.T) {
	m := baseEnv()
	m["SYSTEM_PROMPT"] = "AWS 장애에는 런북 링크를 첨부하라."

	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ExtraSystemPrompt != "AWS 장애에는 런북 링크를 첨부하라." {
		t.Errorf("ExtraSystemPrompt = %q", cfg.ExtraSystemPrompt)
	}
}

func TestSystemPromptFileTakesPrecedence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prompt.md")
	if err := os.WriteFile(path, []byte("file instructions\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := baseEnv()
	m["SYSTEM_PROMPT"] = "inline instructions"
	m["SYSTEM_PROMPT_FILE"] = path

	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ExtraSystemPrompt != "file instructions" {
		t.Errorf("ExtraSystemPrompt = %q, want file content to win", cfg.ExtraSystemPrompt)
	}
}

func TestSystemPromptFileUnreadable(t *testing.T) {
	m := baseEnv()
	m["SYSTEM_PROMPT_FILE"] = filepath.Join(t.TempDir(), "does-not-exist.md")

	_, err := Load(env(m))
	if err == nil {
		t.Fatal("expected error for unreadable SYSTEM_PROMPT_FILE")
	}
	if !strings.Contains(err.Error(), "SYSTEM_PROMPT_FILE") {
		t.Errorf("error %q should mention SYSTEM_PROMPT_FILE", err)
	}
}

func TestMentionRulesValid(t *testing.T) {
	m := baseEnv()
	m["MENTION_RULES"] = `[{"pattern":"(?i)aws","users":["U0AAA1","U0AAA2"]},{"pattern":"github","users":["U0AAA3"]}]`

	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.MentionRules) != 2 {
		t.Fatalf("got %d rules, want 2", len(cfg.MentionRules))
	}
	if !cfg.MentionRules[0].Pattern.MatchString("Amazon AWS outage") {
		t.Error("rule 0 should match case-insensitively")
	}
	if got := cfg.MentionRules[1].Users; len(got) != 1 || got[0] != "U0AAA3" {
		t.Errorf("rule 1 users = %v", got)
	}
}

func TestMentionRulesInvalidUserID(t *testing.T) {
	m := baseEnv()
	m["MENTION_RULES"] = `[{"pattern":"(?i)aws|amazon","users":["@U0INFRA1"]}]`

	_, err := Load(env(m))
	if err == nil {
		t.Fatal("expected error for malformed user id")
	}
	if !strings.Contains(err.Error(), "MENTION_RULES[0]") {
		t.Errorf("error %q should identify rule 0", err)
	}
	if !strings.Contains(err.Error(), "@U0INFRA1") {
		t.Errorf("error %q should name the offending value", err)
	}
}

func TestMentionRulesValidUserIDShapes(t *testing.T) {
	m := baseEnv()
	m["MENTION_RULES"] = `[{"pattern":"(?i)aws","users":["U0INFRA1","W012ABC"]}]`

	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.MentionRules[0].Users; len(got) != 2 || got[0] != "U0INFRA1" || got[1] != "W012ABC" {
		t.Errorf("rule 0 users = %v", got)
	}
}

func TestMentionRulesInvalidJSON(t *testing.T) {
	m := baseEnv()
	m["MENTION_RULES"] = `{"pattern":"aws"}` // not an array

	if _, err := Load(env(m)); err == nil || !strings.Contains(err.Error(), "MENTION_RULES") {
		t.Fatalf("expected MENTION_RULES JSON error, got %v", err)
	}
}

func TestMentionRulesInvalidRegexpAndEmptyUsers(t *testing.T) {
	m := baseEnv()
	m["MENTION_RULES"] = `[{"pattern":"([bad","users":["U1"]},{"pattern":"ok","users":[]}]`

	_, err := Load(env(m))
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "MENTION_RULES[0]") {
		t.Errorf("error %q should identify rule 0 (bad regexp)", err)
	}
	if !strings.Contains(err.Error(), "MENTION_RULES[1]") {
		t.Errorf("error %q should identify rule 1 (empty users)", err)
	}
}

// ── mention groups ──────────────────────────────────────────────────────────

func TestMentionGroupsValid(t *testing.T) {
	m := baseEnv()
	m["MENTION_GROUPS"] = `{"infra":{"users":["U0INFRA1"],"description":"AWS/GCP/네트워크 인프라 장애"},
		"backend":{"users":["U0DEV1","W012ABC"],"description":"API/DB 백엔드 서비스 영향"}}`

	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.MentionGroups) != 2 {
		t.Fatalf("got %d groups, want 2: %v", len(cfg.MentionGroups), cfg.MentionGroups)
	}
	infra := cfg.MentionGroups["infra"]
	if len(infra.Users) != 1 || infra.Users[0] != "U0INFRA1" {
		t.Errorf("infra users = %v", infra.Users)
	}
	if infra.Description != "AWS/GCP/네트워크 인프라 장애" {
		t.Errorf("infra description = %q", infra.Description)
	}
	if got := cfg.MentionGroups["backend"].Users; len(got) != 2 || got[1] != "W012ABC" {
		t.Errorf("backend users = %v", got)
	}
	// Keys reach the LLM (schema enum, prompt listing): the order must be
	// stable rather than map-iteration order.
	if got := cfg.MentionGroupKeys(); len(got) != 2 || got[0] != "backend" || got[1] != "infra" {
		t.Errorf("MentionGroupKeys() = %v, want sorted [backend infra]", got)
	}
}

func TestMentionGroupsInvalid(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  []string // substrings the aggregated error must name
	}{
		{
			name:  "empty description",
			value: `{"infra":{"users":["U0INFRA1"],"description":"  "}}`,
			want:  []string{`MENTION_GROUPS["infra"]`, "description"},
		},
		{
			name:  "missing description",
			value: `{"infra":{"users":["U0INFRA1"]}}`,
			want:  []string{`MENTION_GROUPS["infra"]`, "description"},
		},
		{
			name:  "invalid user id",
			value: `{"infra":{"users":["@U0INFRA1"],"description":"인프라"}}`,
			want:  []string{`MENTION_GROUPS["infra"]`, "@U0INFRA1"},
		},
		{
			name:  "empty users",
			value: `{"infra":{"users":[],"description":"인프라"}}`,
			want:  []string{`MENTION_GROUPS["infra"]`, "users is empty"},
		},
		{
			name:  "invalid group key",
			value: `{"Infra Team":{"users":["U0INFRA1"],"description":"인프라"}}`,
			want:  []string{`MENTION_GROUPS["Infra Team"]`, "invalid group key"},
		},
		{
			name:  "group key too long",
			value: `{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa":{"users":["U0INFRA1"],"description":"인프라"}}`,
			want:  []string{"invalid group key"},
		},
		{
			name:  "not a JSON object",
			value: `[{"users":["U0INFRA1"],"description":"인프라"}]`,
			want:  []string{"MENTION_GROUPS", "valid JSON"},
		},
		{
			name: "every problem reported at once",
			value: `{"infra":{"users":[],"description":"인프라"},
				"backend":{"users":["U0DEV1"],"description":""}}`,
			want: []string{`MENTION_GROUPS["infra"]`, `MENTION_GROUPS["backend"]`},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := baseEnv()
			m["MENTION_GROUPS"] = tc.value

			_, err := Load(env(m))
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q should mention %q", err, want)
				}
			}
		})
	}
}

func TestMentionGroupsUnset(t *testing.T) {
	cfg, err := Load(env(baseEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.MentionGroups) != 0 {
		t.Errorf("MentionGroups = %v, want empty when MENTION_GROUPS is unset", cfg.MentionGroups)
	}
	if len(cfg.MentionGroupKeys()) != 0 {
		t.Errorf("MentionGroupKeys() = %v, want empty", cfg.MentionGroupKeys())
	}
	if cfg.MentionGroupsMode != MentionGroupsModeLogOnly {
		t.Errorf("MentionGroupsMode = %q, want the log-only default", cfg.MentionGroupsMode)
	}
}

func TestMentionGroupsEmptyObjectIsUnset(t *testing.T) {
	m := baseEnv()
	m["MENTION_GROUPS"] = `{}`

	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.MentionGroups) != 0 {
		t.Errorf("MentionGroups = %v, want empty for an empty JSON object", cfg.MentionGroups)
	}
}

func TestMentionGroupsMode(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		want    MentionGroupsMode
		wantErr []string
	}{
		{name: "default is log-only", value: "", want: MentionGroupsModeLogOnly},
		{name: "explicit log-only", value: "log-only", want: MentionGroupsModeLogOnly},
		{name: "live", value: "live", want: MentionGroupsModeLive},
		{name: "case insensitive", value: "LIVE", want: MentionGroupsModeLive},
		{name: "trimmed", value: " live\n", want: MentionGroupsModeLive},
		{name: "invalid", value: "dry", wantErr: []string{"MENTION_GROUPS_MODE", "dry", "log-only", "live"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := baseEnv()
			m["MENTION_GROUPS"] = `{"infra":{"users":["U0INFRA1"],"description":"인프라 장애"}}`
			m["MENTION_GROUPS_MODE"] = tc.value

			cfg, err := Load(env(m))
			if len(tc.wantErr) > 0 {
				if err == nil {
					t.Fatalf("expected error for MENTION_GROUPS_MODE=%q", tc.value)
				}
				for _, want := range tc.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q should mention %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.MentionGroupsMode != tc.want {
				t.Errorf("MentionGroupsMode = %q, want %q", cfg.MentionGroupsMode, tc.want)
			}
		})
	}
}

func TestLogStartupIncludesMentionGroupsAndMode(t *testing.T) {
	m := baseEnv()
	m["MENTION_GROUPS"] = `{"infra":{"users":["U0INFRA1"],"description":"인프라 장애"},"backend":{"users":["U0DEV1"],"description":"백엔드 영향"}}`
	m["MENTION_GROUPS_MODE"] = "live"
	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	var buf bytes.Buffer
	cfg.LogStartup(slog.New(slog.NewTextHandler(&buf, nil)))

	out := buf.String()
	for _, want := range []string{"backend", "infra", "mention_groups_mode=live"} {
		if !strings.Contains(out, want) {
			t.Errorf("startup log missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "level=WARN") {
		t.Errorf("did not expect a warning when groups and mode are both configured:\n%s", out)
	}
}

func TestLogStartupWarnsModeWithoutGroups(t *testing.T) {
	m := baseEnv()
	m["MENTION_GROUPS_MODE"] = "live"
	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	var buf bytes.Buffer
	cfg.LogStartup(slog.New(slog.NewTextHandler(&buf, nil)))

	out := buf.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "MENTION_GROUPS_MODE") {
		t.Errorf("expected a WARN about a mode configured without groups:\n%s", out)
	}
}

func TestLogStartupDoesNotWarnForDefaultModeWithoutGroups(t *testing.T) {
	// The overwhelmingly common case: neither variable is set. The mode is
	// only the default here, so warning about it would nag every existing
	// deployment on every restart.
	cfg, err := Load(env(baseEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	var buf bytes.Buffer
	cfg.LogStartup(slog.New(slog.NewTextHandler(&buf, nil)))

	if strings.Contains(buf.String(), "level=WARN") {
		t.Errorf("unexpected warning when neither MENTION_GROUPS nor MENTION_GROUPS_MODE is set:\n%s", buf.String())
	}
}

func TestLogStartupMasksSecrets(t *testing.T) {
	m := baseEnv()
	m["MENTION_RULES"] = `[{"pattern":"(?i)aws","users":["U0AAA1"]}]`
	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	var buf bytes.Buffer
	cfg.LogStartup(slog.New(slog.NewTextHandler(&buf, nil)))

	out := buf.String()
	for _, secret := range []string{"xoxb-secret-bot", "xapp-secret-app", "sk-ant-secret"} {
		if strings.Contains(out, secret) {
			t.Errorf("startup log leaks secret %q:\n%s", secret, out)
		}
	}
	for _, want := range []string{"C0SRC", "C0DST", "anthropic", DefaultAnthropicModel} {
		if !strings.Contains(out, want) {
			t.Errorf("startup log missing %q:\n%s", want, out)
		}
	}
}

func TestLogStartupWarnsSameChannel(t *testing.T) {
	m := baseEnv()
	m["TARGET_CHANNEL_ID"] = m["SOURCE_CHANNEL_ID"]
	cfg, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	var buf bytes.Buffer
	cfg.LogStartup(slog.New(slog.NewTextHandler(&buf, nil)))
	if !strings.Contains(buf.String(), "level=WARN") {
		t.Errorf("expected WARN for same source/target channel:\n%s", buf.String())
	}
}
