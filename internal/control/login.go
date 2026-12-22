package control

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/micah-williamson/cloudready-ground-control/internal/ask"
	"github.com/micah-williamson/cloudready-ground-control/internal/link"
	"github.com/micah-williamson/cloudready-ground-control/internal/login"
)

func (c *Control) login() login.Login {
	return login.Login{Store: c.config.Store, Version: c.config.Version, Computer: c.config.Computer, System: c.config.System, Every: c.config.Times.Login}
}

// telling is how long CloudReady can take to answer when someone logs out. Ground Control can't end before that.
const telling = 10 * time.Second

// LogOut stops the agents and ends the login, here and in CloudReady. open shows an address in the browser.
func (c *Control) LogOut(open func(string) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ending {
		return
	}
	c.log("Logging out, from the menu")
	c.working.Go(func() {
		ctx, done := context.WithTimeout(context.Background(), telling)
		defer done()
		err := c.login().Out(ctx, c.Reload)
		if err == nil {
			return
		}
		c.log("Logging out: %v", err)
		if !errors.Is(err, login.ErrUntold) {
			return // still logged in
		}
		c.say("Press “Disconnect” in CloudReady too")
		answer, _ := c.config.Desktop.Ask(c.life, ask.Question{
			Title: "Logged out on this computer only",
			Text:  "CloudReady couldn’t be reached. Press “Disconnect” at this computer in your account settings there too.",
			Yes:   "Open CloudReady", No: "Close",
		})
		if answer == ask.Yes {
			c.browse(open, c.now().Server+"/app/account")
		}
	})
}

// LogIn logs this computer in again, through the browser. While that is under way, it opens the page once more.
func (c *Control) LogIn(open func(string) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.ending:
	case c.again != nil:
		select {
		case c.again <- struct{}{}:
		default:
		}
	default:
		again := make(chan struct{}, 1)
		c.again = again
		c.working.Go(func() {
			for c.logIn(open, again) {
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			c.again = nil
		})
	}
}

// logIn tries it once, and says whether to try again.
func (c *Control) logIn(open func(string) error, again <-chan struct{}) bool {
	ctx, cancel := context.WithCancel(c.life)
	defer cancel()
	var shown sync.WaitGroup
	c.say("")
	now, _, err := c.login().In(ctx, func(code, address string) {
		c.say("The code is " + code)
		c.browse(open, address)
		shown.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-again:
					c.browse(open, address)
				}
			}
		})
		shown.Go(func() {
			for {
				answer, _ := c.config.Desktop.Ask(ctx, ask.Question{
					Title: "Log in in your browser", Text: "The page there has to show this code too: " + code, Yes: "Open it again", No: "Cancel",
				})
				switch answer {
				case ask.Yes:
					c.browse(open, address)
					continue
				case ask.No:
					cancel()
				}
				return // closed: the code is in the menu too
			}
		})
	})
	stopped := ctx.Err() != nil // by the person, or because Ground Control ends
	cancel()
	shown.Wait()
	switch {
	case err == nil:
		c.say("")
		c.log("Logged in as %s", now.Account)
		c.Reload()
		return false
	case stopped, errors.Is(err, link.ErrOver):
		c.say("")
		c.log("Not logged in: it was cancelled, or it took too long")
		return false
	}
	c.log("Not logged in: %v", err)
	c.say("Couldn’t log in")
	asking, done := context.WithCancel(c.life)
	defer done()
	pressed := make(chan bool, 1)
	go func() { // pressing "Log in" in the menu again is an answer too
		select {
		case <-again:
			pressed <- true
			done()
		case <-asking.Done():
		}
	}()
	answer, _ := c.config.Desktop.Ask(asking, ask.Question{Title: "Couldn’t log in", Text: err.Error(), Yes: "Try again", No: "Close"})
	return answer == ask.Yes || len(pressed) > 0
}

func (c *Control) browse(open func(string) error, address string) {
	if err := open(address); err != nil {
		c.log("The browser couldn't be opened: %v. The address is %s", err, address)
	}
}

// say puts a line into the menu for as long as nobody is logged in.
func (c *Control) say(notice string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.notice != notice {
		c.notice = notice
		c.tell()
	}
}
