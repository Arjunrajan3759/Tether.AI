package skills

import (
	"sync"
	"sync/atomic"
)

type Registry interface {
	Snapshot() []Skill
	Get(name string) (Skill, bool)
	MatchSlash(line string) (Skill, string, bool)
	Reload() error
}

type FileRegistry struct {
	dir      string
	snapshot atomic.Value
	reloadMu sync.Mutex
}

var _ Registry = (*FileRegistry)(nil)

func NewRegistry(dir string) (*FileRegistry, error) {
	r := &FileRegistry{dir: dir}
	r.snapshot.Store([]Skill{})
	if err := r.Reload(); err != nil {
		return nil, err
	}
	return r, nil
}
func (r *FileRegistry) Reload() error {
	r.reloadMu.Lock()
	defer r.reloadMu.Unlock()
	skills, err := Load(r.dir)
	if err != nil {
		return err
	}
	r.snapshot.Store(skills)
	return nil
}
func (r *FileRegistry) Snapshot() []Skill {
	// Readers get a detached, consistent view, including nested tool schemas.
	snapshot := r.snapshot.Load().([]Skill)
	result := make([]Skill, len(snapshot))
	for i, skill := range snapshot {
		result[i] = skill
		if skill.Tools != nil {
			result[i].Tools = make([]Tool, len(skill.Tools))
		}
		for j, tool := range skill.Tools {
			result[i].Tools[j] = tool
			result[i].Tools[j].Parameters = cloneValue(tool.Parameters).(map[string]any)
		}
	}
	return result
}

func cloneValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		copy := make(map[string]any, len(typed))
		for key, item := range typed {
			copy[key] = cloneValue(item)
		}
		return copy
	case []any:
		copy := make([]any, len(typed))
		for i, item := range typed {
			copy[i] = cloneValue(item)
		}
		return copy
	default:
		return value
	}
}
func (r *FileRegistry) Get(name string) (Skill, bool) {
	for _, skill := range r.Snapshot() {
		if skill.Name == name {
			return skill, true
		}
	}
	return Skill{}, false
}
func (r *FileRegistry) MatchSlash(line string) (Skill, string, bool) {
	return MatchSlash(r.Snapshot(), line)
}
