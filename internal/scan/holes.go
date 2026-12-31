package scan

import (
	"path"
	"regexp"
	"strings"
)

// Hole is a place where a password or key gets out although none is written there: it is printed, built into the page, or
// handed to somebody else's code in a workflow.
type Hole struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Kind string `json:"kind"` // file, public, printed, inject, target, robot
	Text string `json:"text"`
}

var (
	keyFile  = regexp.MustCompile(`(?i)(^|/)(\.env(\.(local|prod|production|staging|dev|development))?|id_(rsa|dsa|ecdsa|ed25519)|[^/]+\.(p12|pfx|jks|keystore|ppk|mobileprovision)|\.netrc|\.pgpass|\.htpasswd|service[-_]?account[^/]*\.json|credentials\.json)$`)
	public   = regexp.MustCompile(`\b(?:NEXT_PUBLIC|VITE|REACT_APP|EXPO_PUBLIC|NUXT_PUBLIC|GATSBY|PUBLIC|VUE_APP)_(?:[A-Z0-9]+_)*(?:SECRET|PRIVATE_KEY|SERVICE_ROLE|PASSWORD|SECRET_KEY)(?:_[A-Z0-9]+)*\b`)
	printed  = regexp.MustCompile(`(?i)(?:console\.(?:log|info|debug|warn|error)|logger\.\w+|\bprint|\bputs|fmt\.Print\w*|log\.Print\w*)\s*\(?[^;\n]{0,80}?(?:process\.env\s*[,)]|os\.environ\s*[,)]|os\.Environ\(\)|process\.env\.\w*(?:SECRET|PASSWORD|PRIVATE_KEY|API_KEY|ACCESS_TOKEN)\w*\s*[,)]|os\.(?:environ\[|getenv\(|Getenv\()\s*["']\w*(?:SECRET|PASSWORD|PRIVATE_KEY|API_KEY|ACCESS_TOKEN)\w*["'])`)
	inject   = regexp.MustCompile(`\$\{\{[^}]*\bgithub\.(?:head_ref|event\.(?:issue|pull_request|comment|review|review_comment|discussion|head_commit|commits|pages|workflow_run)\b[^}]*\.?(?:title|body|message|name|email|ref|label|default_branch|page_name|head_branch))\b[^}]*\}\}`)
	outside  = regexp.MustCompile(`(?m)^\s*(?:-\s*)?["']?pull_request_target\b|^\s*on:.*\bpull_request_target\b`)
	anybody  = regexp.MustCompile(`\b(?:issues|issue_comment|pull_request(?:_target|_review|_review_comment)?|discussion(?:_comment)?|workflow_run|fork|watch)\b`)
	theirs   = regexp.MustCompile(`ref:\s*["']?\$\{\{[^}]*(?:pull_request\.head\.(?:sha|ref)|github\.head_ref|refs/pull/)`)
	robot    = regexp.MustCompile(`(?i)(?:allowed_non_write_users|allow-users|allowed_bots)\s*:\s*["']?\*|danger-full-access|--yolo\b|--dangerously-skip-permissions|--dangerously-bypass-approvals`)
	robotUse = regexp.MustCompile(`(?i)claude-code-action|run-gemini-cli|codex-action|ai-inference|\bclaude\b|\bcodex\b|\bgemini\b`)
	runs     = regexp.MustCompile(`^(\s*)(?:-\s*)?(run|script)\s*:\s*(.*)$`)
)

// Holes looks for these places in one file.
func Holes(p string, b []byte) (out []Hole) {
	if keyFile.MatchString(p) && len(b) > 0 {
		out = append(out, Hole{p, 1, "file", path.Base(p)})
	}
	if len(b) > 1<<20 || Skip(p) || harmless.MatchString(p) && !strings.HasPrefix(path.Base(p), ".env") {
		return
	}
	text := string(b)
	flow := strings.Contains("/"+p, "/.github/workflows/") && (strings.HasSuffix(p, ".yml") || strings.HasSuffix(p, ".yaml"))
	ext := strings.ToLower(path.Ext(p))
	code := ext == "" || strings.Contains(" .js .jsx .ts .tsx .mjs .cjs .vue .svelte .astro .py .go .rb .env .sh .toml .yml .yaml .json ", " "+ext+" ") || strings.HasPrefix(path.Base(p), ".env")
	if !flow && !(code && (strings.Contains(text, "environ") || strings.Contains(text, "env.") || strings.Contains(text, "env,") || strings.Contains(text, "env)") || strings.Contains(text, "Getenv") || strings.Contains(text, "PUBLIC") || strings.Contains(text, "VITE_") || strings.Contains(text, "REACT_APP_") || strings.Contains(text, "VUE_APP_") || strings.Contains(text, "GATSBY_"))) {
		return
	}
	add := func(line int, kind, s string) { out = append(out, Hole{p, line + 1, kind, clipped(s)}) }
	in, depth := false, 0
	open := flow && anybody.MatchString(text) // only what a stranger can start
	target := flow && outside.MatchString(text)
	seen := map[string]bool{}
	for i, s := range strings.Split(text, "\n") {
		if len(s) > 2000 {
			continue
		}
		t := strings.TrimSpace(s)
		if flow {
			if strings.HasPrefix(t, "#") {
				continue
			}
			if in && t != "" && len(s)-len(strings.TrimLeft(s, " ")) <= depth {
				in = false
			}
			part := ""
			if m := runs.FindStringSubmatch(s); m != nil {
				in, depth, part = true, len(m[1]), m[3]
			} else if in {
				part = s
			}
			if open && inject.MatchString(part) {
				add(i, "inject", t)
			}
			if target && theirs.MatchString(s) {
				add(i, "target", t)
			}
			if robot.MatchString(s) && robotUse.MatchString(text) {
				add(i, "robot", t)
			}
			continue
		}
		if m := public.FindString(s); m != "" && !seen[m] {
			seen[m] = true
			add(i, "public", m)
		}
		if !strings.HasPrefix(t, "//") && !strings.HasPrefix(t, "#") && printed.MatchString(s) {
			add(i, "printed", t)
		}
	}
	return
}

func clipped(s string) string {
	if len(s) > 160 {
		s = strings.ToValidUTF8(s[:160], "") + "…"
	}
	h, _ := Hide("", s)
	return h
}
