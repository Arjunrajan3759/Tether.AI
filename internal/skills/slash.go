package skills

import (
	"strings"
	"unicode"
)

func MatchSlash(skills []Skill, line string) (Skill, string, bool) {
	line = strings.TrimSpace(line)
	token, args := line, ""
	if i := strings.IndexFunc(line, unicode.IsSpace); i >= 0 {
		token = line[:i]
		args = strings.TrimSpace(line[i:])
	}
	if !strings.HasPrefix(token, "/") {
		return Skill{}, "", false
	}
	for _, skill := range skills {
		if skill.Enabled && skill.Trigger != "" && token == skill.Trigger {
			return skill, strings.TrimSpace(args), true
		}
	}
	return Skill{}, "", false
}
