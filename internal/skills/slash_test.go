package skills

import "testing"

func TestMatchSlashExactToken(t *testing.T) {
	library := []Skill{{Name: "echo", Trigger: "/echo", Enabled: true}, {Name: "disabled", Trigger: "/disabled", Enabled: false}}
	for _, tc := range []struct {
		line, args string
		matched    bool
	}{
		{"/echo hello", "hello", true},
		{"  /echo\t a  b  ", "a  b", true},
		{"/echo\u2003hello", "hello", true},
		{"/echo\nhello", "hello", true},
		{"/echo", "", true},
		{"/echoes hello", "", false},
		{"text /echo hello", "", false},
		{"/disabled hello", "", false},
		{"/Echo hello", "", false},
		{"/", "", false},
	} {
		t.Run(tc.line, func(t *testing.T) {
			skill, args, ok := MatchSlash(library, tc.line)
			if ok != tc.matched || args != tc.args || ok && skill.Name != "echo" {
				t.Fatalf("got %q %q %v", skill.Name, args, ok)
			}
		})
	}
}
