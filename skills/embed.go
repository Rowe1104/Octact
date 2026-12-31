// Package skills provides the offline Octact skill catalog.
package skills

import (
	"embed"
	"strings"
)

//go:embed */SKILL.md
var files embed.FS

type Skill struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Content     string `json:"content"`
}

func All() []Skill {
	entries, _ := files.ReadDir(".")
	out := make([]Skill, 0, len(entries))
	for _, e := range entries {
		data, _ := files.ReadFile(e.Name() + "/SKILL.md")
		out = append(out, guide(e.Name(), string(data)))
	}
	return out
}

// Keep the experimental guide separate from the five full-node Skills.
//
//go:embed experimental/octact-lan-status/SKILL.md
var statusGuide string

func StatusOnly() []Skill {
	return []Skill{guide("octact-lan-status", statusGuide)}
}

func guide(name, content string) Skill {
	s := Skill{Name: name, Content: content}
	for line := range strings.SplitSeq(s.Content, "\n") {
		if d, ok := strings.CutPrefix(line, "description: "); ok {
			s.Description = d
		}
		if title, ok := strings.CutPrefix(line, "# "); ok {
			s.Title = title
			break
		}
	}
	return s
}
