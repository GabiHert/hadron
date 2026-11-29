package sessions

import (
	"strings"

	"github.com/GabiHert/hadron/internal/prompts"
)

// A card's prompt says once where to answer (card_report, question_ask, the card chat). After a
// compaction or a long session that can fade, so Hadron adds a one-line reminder under every
// message it types into a session: the reply footer. Its text is the footer_session and
// footer_planner prompts, editable per workspace in Prompts.

// footerMark starts every footer. A text whose last line starts with it already has one.
const footerMark = "(Hadron:"

// HasFooter says whether text already ends with a reply footer.
func HasFooter(text string) bool {
	t := strings.TrimRight(text, " \t\r\n")
	if i := strings.LastIndexByte(t, '\n'); i >= 0 {
		t = t[i+1:]
	}
	return strings.HasPrefix(strings.TrimSpace(t), footerMark)
}

// AddFooter puts footer on its own line under text, unless there is no footer, the text already
// ends with one, or the text is a slash command (/compact), which a second line would break.
func AddFooter(text, footer string) string {
	footer = strings.TrimSpace(footer)
	if footer == "" || strings.TrimSpace(text) == "" || HasFooter(text) || strings.HasPrefix(strings.TrimSpace(text), "/") {
		return text
	}
	return strings.TrimRight(text, " \t\r\n") + "\n" + footer
}

// footer renders a workspace's footer prompt of kind with channel. An empty template turns the
// footer off.
func (s *Service) footer(workspaceID, kind, channel string) string {
	tpl := prompts.Default(kind)
	if p, err := s.cfg.Store.Prompts.Get(workspaceID, kind); err == nil && p.Template != nil {
		tpl = *p.Template
	}
	out, _ := prompts.Render(tpl, map[string]string{"channel": channel})
	// One line: a footer edited into several is joined, so it never sends Enter early.
	return strings.Join(strings.Fields(out), " ")
}

// WithCardFooter adds the session reply footer to text typed into a card's session.
func (s *Service) WithCardFooter(workspaceID, text string) string {
	return AddFooter(text, s.footer(workspaceID, prompts.KindFooterSession, ""))
}

// WithPlannerFooter adds the planner reply footer to a line typed into the planner, naming the
// channel the line belongs to (see PlannerReplyChannel).
func (s *Service) WithPlannerFooter(workspaceID, line string) string {
	return AddFooter(line, s.footer(workspaceID, prompts.KindFooterPlanner, PlannerReplyChannel(line)))
}

// PlannerReplyChannel is the channel the planner answers a line on, read from its tag:
// "[KEY nick] text" and "[KEY nick · report] ..." are the card's channel, card:KEY (card:nick when
// it has no key); "[planner] ...", "[Hadron] ..." and anything else is the planner chat. A rule's
// line, "[rule · name] [KEY nick] ...", belongs to the card it names.
func PlannerReplyChannel(line string) string {
	tag, rest, ok := leadingTag(line)
	if !ok {
		return "planner"
	}
	if strings.HasPrefix(tag, "rule") {
		if tag2, _, ok := leadingTag(rest); ok {
			tag = tag2
		} else {
			return "planner"
		}
	}
	if i := strings.Index(tag, " · "); i >= 0 {
		tag = tag[:i]
	}
	tag = strings.TrimSpace(tag)
	switch {
	case tag == "" || tag == "planner" || tag == "Hadron" || tag == "you" || strings.HasPrefix(tag, "rule"):
		return "planner"
	}
	return "card:" + strings.Fields(tag)[0]
}

// leadingTag splits "[tag] rest" into tag and rest.
func leadingTag(s string) (tag, rest string, ok bool) {
	s = strings.TrimLeft(s, " ")
	if !strings.HasPrefix(s, "[") {
		return "", s, false
	}
	end := strings.IndexByte(s, ']')
	if end < 0 {
		return "", s, false
	}
	return s[1:end], strings.TrimLeft(s[end+1:], " "), true
}
