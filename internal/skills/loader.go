package skills

import (
	"bytes"
	"encoding/json"
	"fmt"
	"gopkg.in/yaml.v3"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var toolNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func Load(dir string) ([]Skill, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return []Skill{}, nil
	}
	if err != nil {
		return nil, err
	}
	result := []Skill{}
	names := map[string]bool{}
	triggers := map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skill, err := loadFile(filepath.Join(dir, entry.Name(), "skill.yaml"))
		if err != nil {
			slog.Warn("skipping skill", "directory", entry.Name(), "error", err)
			continue
		}
		if names[skill.Name] || (skill.Trigger != "" && triggers[skill.Trigger]) {
			slog.Warn("skipping duplicate skill", "name", skill.Name)
			continue
		}
		names[skill.Name] = true
		if skill.Trigger != "" {
			triggers[skill.Trigger] = true
		}
		result = append(result, skill)
	}
	return result, nil
}

func loadFile(path string) (Skill, error) {
	skill := Skill{Enabled: true, Runner: "none"}
	data, err := os.ReadFile(path)
	if err != nil {
		return skill, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&skill); err != nil {
		return skill, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return skill, fmt.Errorf("expected one YAML document")
	}
	if strings.TrimSpace(skill.Name) == "" || strings.TrimSpace(skill.Description) == "" {
		return skill, fmt.Errorf("name and description are required")
	}
	if skill.Trigger != "" && (!strings.HasPrefix(skill.Trigger, "/") || len(skill.Trigger) < 2 || strings.ContainsAny(skill.Trigger, " \t\r\n")) {
		return skill, fmt.Errorf("invalid slash trigger")
	}
	if skill.Runner != "none" {
		return skill, fmt.Errorf("runners are not supported yet")
	}
	for _, tool := range skill.Tools {
		if !toolNamePattern.MatchString(tool.Name) || strings.TrimSpace(tool.Description) == "" || tool.Parameters == nil {
			return skill, fmt.Errorf("invalid tool definition")
		}
	}
	// YAML can express non-JSON nested mappings. Reject them at the boundary
	// rather than publishing a skill that API serialization cannot represent.
	if _, err := json.Marshal(skill); err != nil {
		return skill, fmt.Errorf("skill must contain JSON-compatible data: %w", err)
	}
	return skill, nil
}
