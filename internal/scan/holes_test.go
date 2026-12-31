package scan

import (
	"strings"
	"testing"
)

func TestHoles(t *testing.T) {
	flow := ".github/workflows/a.yml"
	for _, x := range []struct{ kind, path, text string }{
		{"file", "app/.env", "A=1"},
		{"file", "keys/id_ed25519", "x"},
		{"public", "src/db.ts", "const k = import.meta.env.VITE_SUPABASE_SERVICE_ROLE_KEY"},
		{"public", "web/.env.example", "NEXT_PUBLIC_STRIPE_SECRET_KEY="},
		{"printed", "src/a.js", "console.log('env', process.env)"},
		{"printed", "src/a.ts", "console.log(process.env.STRIPE_SECRET_KEY)"},
		{"printed", "a.py", `print(os.environ["DB_PASSWORD"])`},
		{"inject", flow, "on: issues\njobs:\n  a:\n    steps:\n      - run: |\n          echo \"${{ github.event.issue.title }}\"\n"},
		{"inject", flow, "on: [pull_request]\njobs:\n  a:\n    steps:\n      - run: git checkout ${{ github.head_ref }}\n"},
		{"target", flow, "on:\n  pull_request_target:\njobs:\n  a:\n    steps:\n      - uses: actions/checkout@v4\n        with:\n          ref: ${{ github.event.pull_request.head.sha }}\n"},
		{"robot", flow, "steps:\n  - uses: anthropics/claude-code-action@v1\n    with:\n      allowed_non_write_users: \"*\"\n"},
		{"", ".env.example", "A="},
		{"", flow, "on: push\njobs:\n  a:\n    steps:\n      - run: echo ${{ github.event.head_commit.message }}\n"},
		{"", "src/a.ts", "const u = process.env.API_URL; console.log('ready', u)"},
		{"", "src/a.ts", "if (!process.env.API_KEY) console.log('API_KEY is missing')"},
		{"", "src/a.ts", "const k = import.meta.env.VITE_PUBLIC_KEY"},
		{"", flow, "on: pull_request\njobs:\n  a:\n    steps:\n      - env:\n          T: ${{ github.event.issue.title }}\n        run: echo \"$T\"\n"},
		{"", flow, "on: pull_request\njobs:\n  a:\n    steps:\n      - uses: actions/checkout@v4\n        with:\n          ref: ${{ github.event.pull_request.head.sha }}\n"},
	} {
		var k []string
		for _, h := range Holes(x.path, []byte(x.text)) {
			k = append(k, h.Kind)
		}
		if strings.Join(k, " ") != x.kind {
			t.Errorf("%s: %q gives %q, not %q", x.path, x.text, k, x.kind)
		}
	}
}
