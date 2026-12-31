// Which AI tools Revlock can start. Claude Code and Codex get Revlock's own tools and may also look at work, answer
// and plan. Any other tool gets the task as words, works in its closed folder, and Revlock hands the result in for it.
package daemon

import (
	"log"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

	"revlock/internal/agents"
	"revlock/internal/box"
	"revlock/internal/engine"
)

// preset is a tool that takes its task on the command line.
type preset struct {
	id, title, bin string
	args           []string
	hosts, dirs    []string
	env            []string
	stream         bool // writes the same lines as Claude Code
}

var keys = []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "OPENROUTER_API_KEY"}
var models = []string{"api.anthropic.com", "api.openai.com", "openrouter.ai", "generativelanguage.googleapis.com"}

// presets come from each tool's documentation and from how others start them. Only those noted in the README of a
// release as tried have run here; a wrong one is put right with an own agent of the same kind.
var presets = []preset{
	{"cursor", "Cursor", "cursor-agent", []string{"-p", "--force", "--trust", "--output-format", "stream-json", "{prompt}"}, []string{"*.cursor.sh"}, []string{".cursor", ".config/cursor"}, []string{"CURSOR_API_KEY"}, true},
	{"gemini", "Gemini CLI", "gemini", []string{"-p", "{prompt}", "--approval-mode=yolo"}, []string{"generativelanguage.googleapis.com", "cloudcode-pa.googleapis.com", "oauth2.googleapis.com"}, []string{".gemini"}, []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}, false},
	{"copilot", "GitHub Copilot", "copilot", []string{"-p", "{prompt}", "--allow-all-tools"}, []string{"*.githubcopilot.com", "api.github.com"}, []string{".copilot"}, []string{"COPILOT_GITHUB_TOKEN", "GH_TOKEN"}, false},
	{"opencode", "OpenCode", "opencode", []string{"run", "{prompt}"}, append([]string{"opencode.ai", "models.dev"}, models...), []string{".config/opencode", ".local/share/opencode"}, keys, false},
	{"amp", "Amp", "amp", []string{"--execute", "{prompt}", "--dangerously-allow-all"}, []string{"ampcode.com", "*.ampcode.com"}, []string{".config/amp", ".local/share/amp"}, []string{"AMP_API_KEY"}, false},
	{"aider", "Aider", "aider", []string{"--yes-always", "--message", "{prompt}"}, models, []string{".aider.conf.yml", ".aider"}, keys, false},
	{"goose", "Goose", "goose", []string{"run", "--no-session", "-t", "{prompt}"}, models, []string{".config/goose", ".local/share/goose"}, keys, false},
	{"droid", "Factory Droid", "droid", []string{"exec", "--auto", "high", "{prompt}"}, []string{"*.factory.ai"}, []string{".factory"}, []string{"FACTORY_API_KEY"}, false},
	{"qwen", "Qwen Code", "qwen", []string{"-p", "{prompt}", "--yolo"}, []string{"dashscope.aliyuncs.com", "dashscope-intl.aliyuncs.com"}, []string{".qwen"}, []string{"DASHSCOPE_API_KEY", "OPENAI_API_KEY"}, false},
	{"cline", "Cline", "cline", []string{"--auto-approve", "true", "{prompt}"}, append([]string{"api.cline.bot"}, models...), []string{".cline"}, keys, false},
	{"continue", "Continue", "cn", []string{"-p", "{prompt}", "--auto"}, append([]string{"api.continue.dev"}, models...), []string{".continue"}, append([]string{"CONTINUE_API_KEY"}, keys...), false},
	{"kiro", "Kiro", "kiro-cli", []string{"chat", "--no-interactive", "--trust-all-tools", "{prompt}"}, []string{"*.kiro.dev", "q.us-east-1.amazonaws.com"}, []string{".kiro"}, []string{"KIRO_API_KEY"}, false},
	{"crush", "Crush", "crush", []string{"run", "{prompt}"}, models, []string{".config/crush", ".local/share/crush"}, keys, false},
	{"auggie", "Auggie", "auggie", []string{"--print", "{prompt}"}, []string{"*.augmentcode.com"}, []string{".augment"}, nil, false},
	{"kimi", "Kimi", "kimi", []string{"--prompt", "{prompt}"}, []string{"api.moonshot.ai", "api.kimi.com"}, []string{".kimi"}, []string{"MOONSHOT_API_KEY"}, false},
	{"grok", "Grok", "grok", []string{"-p", "{prompt}", "--permission-mode", "bypassPermissions"}, []string{"api.x.ai"}, []string{".grok"}, []string{"XAI_API_KEY"}, false},
	{"vibe", "Mistral Vibe", "vibe", []string{"-p", "{prompt}", "--agent", "auto-approve"}, []string{"api.mistral.ai"}, []string{".vibe"}, []string{"MISTRAL_API_KEY"}, false},
	{"devin", "Devin", "devin", []string{"-p", "{prompt}", "--permission-mode", "bypass"}, []string{"*.devin.ai"}, []string{".config/devin"}, []string{"DEVIN_API_KEY"}, false},
	{"openclaude", "OpenClaude", "openclaude", []string{"-p", "{prompt}", "--dangerously-skip-permissions"}, models, []string{".openclaude"}, keys, false},
	{"codebuddy", "CodeBuddy", "codebuddy", []string{"-p", "{prompt}", "--dangerously-skip-permissions"}, []string{"*.codebuddy.ai"}, []string{".codebuddy"}, nil, false},
	{"pi", "Pi", "pi", []string{"--print", "{prompt}"}, models, []string{".pi"}, keys, false},
	{"kilo", "Kilo Code", "kilo", []string{"run", "--auto", "{prompt}"}, append([]string{"api.kilo.ai"}, models...), []string{".config/kilo", ".local/share/kilo"}, keys, false},
}

var ansiRe = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

// plainLine takes what a tool prints. The end of it is its summary.
func plainLine(b []byte, say func(kind, text string), a *engine.AgentRun) {
	t := strings.TrimSpace(ansiRe.ReplaceAllString(string(b), ""))
	if t == "" {
		return
	}
	say("said", t)
	if a.Summary += t + "\n"; len(a.Summary) > 2000 {
		a.Summary = strings.ToValidUTF8(a.Summary[len(a.Summary)-1500:], "")
	}
}

func fill(args []string, prompt string) []string {
	out := make([]string, len(args))
	for i, x := range args {
		out[i] = strings.ReplaceAll(x, "{prompt}", prompt)
	}
	return out
}

func plain(p preset) maker {
	m := maker{id: p.id, title: p.title, bin: p.bin, hosts: p.hosts, read: p.dirs, write: p.dirs, env: p.env, line: plainLine,
		args: func(_ *Daemon, _ *engine.AgentRun, _, prompt string, _ float64) []string { return fill(p.args, prompt) }}
	if p.id == "cursor" { // its sign-in is in the keychain, which it may read, as Claude Code may, and never change
		m.read = append(slices.Clone(m.read), "Library/Keychains")
	}
	if p.stream {
		m.line = claudeLine
	}
	return m
}

// withModel is the same tool told to use another model.
func withModel(base maker, name, model string) maker {
	m := base
	m.id, m.title = name, name
	if model != "" {
		args := base.args
		m.args = func(d *Daemon, a *engine.AgentRun, self, prompt string, budget float64) []string {
			l := args(d, a, self, prompt, budget)
			if base.id == "codex" { // its task comes last
				return append(slices.Clone(l[:len(l)-1]), "-m", model, l[len(l)-1])
			}
			return append(l, "--model", model)
		}
	}
	return m
}

var own atomic.Pointer[agents.Setup]

// setup reads the person's file again, so that a change counts at once.
func (d *Daemon) setup() agents.Setup {
	s, err := agents.Read(d.e.Home)
	if err != nil {
		log.Printf("agents.toml is not used: %v", err)
		s = agents.Setup{AtOnce: agents.AtOnce}
	}
	own.Store(&s)
	return s
}

// every is all the tools there could be: the two with Revlock's own tools first, then the others and the person's.
func every() []maker {
	l := slices.Clone(*makers.Load())
	s := own.Load()
	if s == nil {
		return l
	}
	for _, a := range s.Agent {
		if slices.ContainsFunc(l, func(m maker) bool { return m.id == a.Name }) {
			continue
		}
		if a.Like != "" {
			if i := slices.IndexFunc(l, func(m maker) bool { return m.id == a.Like }); i >= 0 {
				l = append(l, withModel(l[i], a.Name, a.Model))
			}
			continue
		}
		l = append(l, plain(preset{id: a.Name, title: a.Name, bin: a.Command[0], args: a.Command[1:], hosts: a.Hosts, dirs: a.Dirs, env: a.Env}))
	}
	for i := range l {
		if more := s.Allow[l[i].id]; len(more) > 0 {
			l[i].hosts = append(slices.Clone(l[i].hosts), more...)
		}
	}
	return l
}

// installed lists what the person can put to work here.
func installed() (out []maker) {
	if box.Available() != nil {
		return nil
	}
	for _, m := range every() {
		if find(m.bin) != "" {
			out = append(out, m)
		}
	}
	return out
}

// Tool is what the command line shows of one.
type Tool struct{ ID, Title, Bin string }

// Tools lists every tool Revlock knows how to start, with the person's own.
func Tools(home string) []Tool {
	s, err := agents.Read(home)
	if err == nil {
		own.Store(&s)
	}
	var out []Tool
	for _, m := range every() {
		out = append(out, Tool{m.id, m.title, m.bin})
	}
	return out
}
