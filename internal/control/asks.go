package control

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Yours is something that an agent of someone else wants to do, and that who runs this computer decides, because it uses their logins.
type Yours struct {
	Request    string         `json:"request"`
	By         string         `json:"by"` // whose agent it is
	Product    string         `json:"product"`
	Permission protocol.Asked `json:"permission"`
	// Exact is what will run, as that agent wrote it. Show it with ask.Visible, and always all of it.
	Exact  string    `json:"exact"`
	Folder string    `json:"folder"`
	Logins []string  `json:"logins"` // of what the command can read the login then, such as "AWS"
	Since  time.Time `json:"since"`
}

func (a *agent) yours() []Yours {
	list := []Yours{}
	for _, q := range a.asks {
		if q.message.To == protocol.ToRunner {
			list = append(list, a.asYours(q))
		}
	}
	return list
}

func (a *agent) asYours(q *request) Yours {
	y := Yours{Request: q.message.Request, By: a.by, Product: a.product.Name, Permission: q.message.Permission, Exact: q.message.Exact, Folder: q.message.Folder,
		Logins: []string{}, Since: q.since}
	if y.Permission == protocol.AskedDeploy {
		y.Logins = settings.Kinds(a.logins)
	}
	if q.logins != nil {
		y.Logins = q.logins
	}
	return y
}

// Question is what the person at this computer reads. `whole` says that the command is in it. Without that, nobody can allow it with this question.
func (y Yours) Question() (q ask.Question, whole bool) {
	q = ask.Question{Title: fmt.Sprintf("Allow %s’s agent to push to main, or merge?", y.By), Text: fmt.Sprintf("%s, in %s. It uses your login for Git.", y.Product, y.Folder), Yes: "Allow", No: "Don’t allow"}
	if y.Permission == protocol.AskedDeploy {
		q.Title = fmt.Sprintf("Allow %s’s agent to deploy?", y.By)
		q.Text = fmt.Sprintf("%s, in %s. ", y.Product, y.Folder)
		if len(y.Logins) > 0 {
			q.Text += fmt.Sprintf("The command, and all code of the project that it runs, can read your logins: %s.", strings.Join(y.Logins, ", "))
		} else {
			q.Text += "The command gets none of your logins for deploying."
		}
	}
	command := ask.Visible(y.Exact)
	if whole = ask.Fits(command); whole {
		q.Text += "\n" + command
	}
	return q, whole
}

// Answer is what the person at this computer said to one of Yours. It says whether that still counted: the first answer does, wherever it is given.
func (c *Control) Answer(id string, allow bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.live {
		i := slices.IndexFunc(a.asks, func(q *request) bool { return q.message.Request == id && q.message.To == protocol.ToRunner })
		if i < 0 {
			continue
		}
		if a.answered == nil {
			a.answered = map[string]bool{}
		}
		a.answered[id] = allow
		c.answers(a, i, agents.Answer{Allow: allow, Logins: allow}, ", on this computer")
		c.out.Put(protocol.Answered{Request: id, Allow: allow})
		return true
	}
	return false
}

// askRunner puts it on the desktop, until ctx ends. Only one of these is there at a time, so that an agent of someone else can't fill the screen. The others
// are in the menu and in CloudReady meanwhile.
func (c *Control) askRunner(ctx context.Context, a *agent, r *request) {
	c.mu.Lock()
	y := a.asYours(r)
	c.mu.Unlock()
	q, whole := y.Question()
	if !whole {
		q.Yes = "Open CloudReady"
		q.Text += "\nThe command is too long to show it here. See all of it in CloudReady, or run: outpost approve"
	}
	answered := func(yes bool) {
		if yes && !whole {
			c.browse(c.config.Open, c.now().Server+"/app/"+a.product.ID+"/outposts")
		} else if !c.Answer(y.Request, yes) {
			c.log("The answer to %s on this computer came too late", y.Request)
		}
	}
	for ctx.Err() == nil {
		select {
		case c.screen <- struct{}{}:
		case <-ctx.Done():
			return
		}
		more := c.once(ctx, r.again, q, answered)
		<-c.screen
		if more {
			continue
		}
		select {
		case <-ctx.Done():
		case <-r.again:
		}
	}
}
