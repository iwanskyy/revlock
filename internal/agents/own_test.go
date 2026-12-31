package agents

import "testing"

func TestOwnAgents(t *testing.T) {
	home := t.TempDir()
	if s, err := Read(home); err != nil || s.AtOnce != AtOnce {
		t.Fatal(s, err)
	}
	good := Own{Name: "mine", Command: []string{"tool", "run", "{prompt}"}, Hosts: []string{"api.example.com"}, Dirs: []string{".tool"}}
	if err := Write(home, Setup{AtOnce: 12, Agent: []Own{good, {Name: "quick", Like: "claude-code", Model: "haiku"}}}); err != nil {
		t.Fatal(err)
	}
	if s, err := Read(home); err != nil || s.AtOnce != 12 || len(s.Agent) != 2 {
		t.Fatal(s, err)
	}
	for _, bad := range []func(*Own){
		func(a *Own) { a.Name = "A b" },
		func(a *Own) { a.Command = []string{"{prompt}"} },
		func(a *Own) { a.Command = nil },
		func(a *Own) { a.Dirs = []string{".ssh"} },
		func(a *Own) { a.Dirs = []string{"."} },
		func(a *Own) { a.Dirs = []string{"../x"} },
		func(a *Own) { a.Dirs = []string{".Aws/sso"} },
		func(a *Own) { a.Hosts = []string{"*.com"} },
		func(a *Own) { a.Hosts = []string{"*"} },
		func(a *Own) { a.Model = "--x" },
	} {
		a := good
		bad(&a)
		if err := Write(home, Setup{Agent: []Own{a}}); err == nil {
			t.Fatalf("taken: %+v", a)
		}
	}
}
