package control

import (
	"context"
	"fmt"

	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// LimitPicker is the small question of the system for the agent limit. `now` is the present one, and one of `choices`. It gives 0 when the person closed
// it, or when the system has no such question and it said how to change the limit instead.
type LimitPicker func(ctx context.Context, now int, choices []int) (int, error)

// ChooseLimit lets the person choose how many agents run at a time. While that is under way, it does nothing.
func (c *Control) ChooseLimit(pick LimitPicker) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ending || c.limiting || c.broken != nil {
		return
	}
	c.limiting = true
	before := c.settings
	c.working.Go(func() {
		chosen, err := pick(c.life, before.AgentLimit, before.AgentLimits())
		if err != nil {
			c.log("The agent limit can't be asked for here: %v. Run \"outpost limit <number>\"", err)
		} else if chosen != 0 && chosen != before.AgentLimit && c.life.Err() == nil {
			c.SetLimit(chosen, "in a question on the desktop") // a failure is in the log
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.limiting = false
	})
}

// SetLimit changes how many agents run at a time. It counts at once, and stops nobody: while there are more, no new one starts.
func (c *Control) SetLimit(limit int, where string) error {
	return c.Change(fmt.Sprintf("the agent limit is %d, %s", limit, where), func(s *settings.Settings) error { return s.SetAgentLimit(limit) })
}
