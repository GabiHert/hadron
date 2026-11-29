package actions

import (
	"fmt"

	"github.com/GabiHert/hadron/internal/chat"
	"github.com/GabiHert/hadron/internal/domain"
)

// mayChoosePriority refuses a card session: the user and the planner decide which cards matter
// most, so a session cannot raise its own.
func mayChoosePriority(c *Call) error {
	if c.Actor.Kind == KindSession {
		return fmt.Errorf("%s may not change a card's priority. The planner or the user sets it; ask with card_report", c.Actor)
	}
	return nil
}

// priorityWords say what a priority does, for the line kept on the card.
var priorityWords = map[string]string{
	domain.PriorityHigh:   "it never sleeps on its own",
	domain.PriorityNormal: "it sleeps after the usual idle time",
	domain.PriorityLow:    "it sleeps after 10 idle minutes and first when the Mac is short of memory",
}

// announcePriority keeps a line on the card's chat saying who changed its priority and what that
// does.
func announcePriority(c *Call, card domain.Card, was string) {
	if was == "" {
		was = domain.PriorityNormal
	}
	if was == card.Priority {
		return
	}
	text := fmt.Sprintf("Priority changed from %s to %s by %s: %s.", was, card.Priority, priorityBy(c.Actor), priorityWords[card.Priority])
	ev := domain.Message{WorkspaceID: card.WorkspaceID, Channel: chat.CardChannel(card.ID), Author: authorOf(c.Actor), Kind: "event", Text: text, Delivered: true}
	_ = c.Store.Messages.Create(&ev)
	c.Touch("messages")
}

func priorityBy(a Actor) string {
	switch a.Kind {
	case KindYou:
		return "you"
	case KindPlanner:
		return "the planner"
	}
	return a.String()
}
