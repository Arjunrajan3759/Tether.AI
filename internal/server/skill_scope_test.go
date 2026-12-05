package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tether-ai/tether/internal/skills"
	examples "github.com/tether-ai/tether/skills"
)

func TestCommandPromptsAreScopedToTheirInvocation(t *testing.T) {
	dir := t.TempDir()
	if err := skills.Bootstrap(dir, examples.Files); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ name, data string }{
		{"global", "name: global\ndescription: Always-on instructions\nsystem: GLOBAL CONTEXT\n"},
		{"translate", "name: translate\ndescription: Translate supplied text\ntrigger: /translate\nsystem: TRANSLATE CONTEXT\n"},
		{"disabled", "name: disabled\ndescription: Disabled command\ntrigger: /disabled\nsystem: DISABLED CONTEXT\nenabled: false\n"},
	} {
		folder := filepath.Join(dir, item.name)
		if err := os.Mkdir(folder, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "skill.yaml"), []byte(item.data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	registry, err := skills.NewRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ line, content, fragment string }{
		{"Write Rust code for binary search", "Write Rust code for binary search", ""},
		{"/echoes unmatched", "/echoes unmatched", ""},
		{"/disabled hello", "/disabled hello", ""},
		{"/echo hello", "hello", "repeat the user's supplied text verbatim"},
		{"/translate hello", "hello", "TRANSLATE CONTEXT"},
	} {
		t.Run(tc.line, func(t *testing.T) {
			messages, _, content := skillPlan(registry, tc.line)
			if content != tc.content {
				t.Fatalf("message rewritten: %q", content)
			}
			var joined strings.Builder
			for _, message := range messages {
				joined.WriteString(message.Content)
				joined.WriteByte('\n')
			}
			text := joined.String()
			if !strings.Contains(text, "GLOBAL CONTEXT") || strings.Contains(text, "DISABLED CONTEXT") {
				t.Fatal("global/disabled prompt isolation failed")
			}
			for _, fragment := range []string{"repeat the user's supplied text verbatim", "TRANSLATE CONTEXT"} {
				if strings.Contains(text, fragment) != (tc.fragment == fragment) {
					t.Fatalf("unrelated command prompt leaked: %s", text)
				}
			}
			if (tc.fragment != "") != strings.Contains(text, "invoked skill") {
				t.Fatal("invocation note scope is wrong")
			}
		})
	}
}
