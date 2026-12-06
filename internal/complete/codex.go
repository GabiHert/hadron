package complete

import (
	"path/filepath"
	"strings"
	"unicode"
)

// CodexCommands exposes workspace skills in Hadron's slash menu. The shared-asset
// installer gives command adapters a distinct native name so it can also port a
// skill with the same name. As in Claude, the command takes precedence.
func CodexCommands(dir string) []Command {
	skills := scanSkills(filepath.Join(dir, ".agents", "skills"), SourceProject)
	out := make([]Command, 0, len(skills))
	seen := make(map[string]bool)
	for _, skill := range skills {
		if name, ok := strings.CutPrefix(skill.Name, "command-"); ok {
			skill.Name = strings.ReplaceAll(name, "--", ":")
			skill.Kind = KindCommand
			seen[skill.Name] = true
			out = append(out, skill)
		}
	}
	for _, skill := range skills {
		if !strings.HasPrefix(skill.Name, "command-") && !seen[skill.Name] {
			out = append(out, skill)
		}
	}
	return out
}

// CodexInput translates only recognized workspace invocations. Native CLI
// commands, ordinary chat, and every byte after the command name pass through.
func CodexInput(dir, text string) string {
	if dir == "" || !strings.HasPrefix(text, "/") {
		return text
	}
	end := strings.IndexFunc(text, unicode.IsSpace)
	if end < 0 {
		end = len(text)
	}
	name := text[1:end]
	for _, command := range CodexCommands(dir) {
		if command.Name == name {
			if command.Kind == KindCommand {
				name = "command-" + strings.ReplaceAll(name, ":", "--")
			}
			return "$" + name + text[end:]
		}
	}
	return text
}
