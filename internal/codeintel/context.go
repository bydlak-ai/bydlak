package codeintel

import (
	"strconv"
	"strings"

	"github.com/bydlak-ai/bydlak/internal/core"
)

const repeatNote = "[same excerpt as above]"

// SearchContext projects only the history still visible to the provider. No
// remembered excerpt can outlive compaction or leak between sessions.
func SearchContext(msgs []core.Message) []core.Message {
	var out []core.Message
	seen := make(map[string]string)
	var calls []core.ToolCall
	for i, m := range msgs {
		switch m.Role {
		case core.RoleAssistant:
			calls = m.ToolCalls
		case core.RoleTool:
			for _, c := range calls {
				if c.ID == "" || c.ID != m.ToolCallID || c.Name != "search_code" {
					continue
				}
				if text := compactHits(m.Content, seen); text != m.Content {
					if out == nil {
						out = append([]core.Message(nil), msgs...)
					}
					out[i].Content = text
				}
				break
			}
		default:
			clear(seen)
			calls = nil
		}
	}
	if out != nil {
		return out
	}
	return msgs
}

func compactHits(text string, seen map[string]string) string {
	lines := strings.Split(text, "\n")
	open, end, ok := fenceBounds(lines)
	if !ok {
		return text
	}
	var b strings.Builder
	start := 0
	for i, rank := open+1, 1; i < end; rank++ {
		m := searchTitle.FindStringSubmatch(lines[i])
		if m == nil || m[1] != strconv.Itoa(rank) {
			break
		}
		j := i + 1
		for j < end {
			if lines[j-1] == "" && strings.HasPrefix(lines[j], strconv.Itoa(rank+1)+". ") && searchTitle.MatchString(lines[j]) {
				break
			}
			j++
		}
		body := trimTrailingBlank(lines[i+1 : j])
		snippet := strings.Join(body, "\n")
		key := m[2] + strings.Fields(m[3])[0]
		if len(snippet) > len(repeatNote) && seen[key] == snippet {
			b.WriteString(strings.Join(lines[start:i+1], "\n"))
			b.WriteByte('\n')
			b.WriteString(repeatNote)
			b.WriteByte('\n')
			start = i + 1 + len(body)
		}
		seen[key] = snippet
		i = j
	}
	if start == 0 {
		return text
	}
	b.WriteString(strings.Join(lines[start:], "\n"))
	return b.String()
}
