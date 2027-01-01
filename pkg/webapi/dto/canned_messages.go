package dto

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxCannedMessages caps the size of the pick list.
const MaxCannedMessages = 50

// CannedMessages is the whole canned message list, in display order.
type CannedMessages struct {
	Messages []string `json:"messages"`
}

// Normalize trims every entry and rejects blanks, over-long text and an
// over-long list.
func (c *CannedMessages) Normalize() error {
	if len(c.Messages) > MaxCannedMessages {
		return fmt.Errorf("at most %d canned messages", MaxCannedMessages)
	}
	out := make([]string, 0, len(c.Messages))
	for _, m := range c.Messages {
		m = strings.TrimSpace(m)
		if m == "" {
			return fmt.Errorf("canned message is empty")
		}
		if utf8.RuneCountInString(m) > MaxMessageTextUnsafe {
			return fmt.Errorf("canned message exceeds %d characters", MaxMessageTextUnsafe)
		}
		out = append(out, m)
	}
	c.Messages = out
	return nil
}
