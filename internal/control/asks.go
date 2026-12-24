package control

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Yours is something that an agent of someone else wants to do, and that who runs this computer decides, because it uses their logins.
type Yours struct {
	Request    string         `json:"request"`
	By         string         `json:"by"`      // whose agent it is
	Product    string         `json:"product"` // its name
	ProductID  string         `json:"productId"`
	Permission protocol.Asked `json:"permission"`
	// Exact is what will run, as that agent wrote it. Show it with ask.Visible, and always all of it.
	Exact  string    `json:"exact"`
	Folder string    `json:"folder"`
	Logins []string  `json:"logins"` // of what the command can read the login then, such as "AWS"
	Since  time.Time `json:"since"`
	// Why are the permissions that it is asked for, as the message has them.
	Why []protocol.Why `json:"why"`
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
	y := Yours{Request: q.message.Request, By: a.by, Product: a.product.Name, ProductID: a.product.ID, Permission: q.message.Permission, Exact: q.message.Exact, Folder: q.message.Folder,
		Logins: []string{}, Since: q.since, Why: q.message.Why}
	if y.Permission == protocol.AskedDeploy {
		y.Logins = settings.Kinds(a.logins)
	}
	if q.logins != nil {
		y.Logins = q.logins
	}
	return y
}

// About says what else there is to know before the answer: the product, the folder and what of this computer the command uses.
func (y Yours) About() string {
	text := fmt.Sprintf("%s, in %s. ", y.Product, y.Folder)
	switch {
	case y.Permission != protocol.AskedDeploy:
		return text + "It uses your login for Git." + y.because()
	case len(y.Logins) > 0:
		return text + fmt.Sprintf("The command, and all code of the project that it runs, can read your logins: %s.", strings.Join(y.Logins, ", ")) + y.because()
	}
	return text + "The command gets none of your logins for deploying." + y.because()
}

// because is a line of its own about why it is asked, when the title doesn't say all of it: a part of the command set it off, or more than one permission.
func (y Yours) because() string {
	if len(y.Why) == 0 || len(y.Why) == 1 && len(y.Why[0].Found) == 0 {
		return ""
	}
	all := make([]string, len(y.Why))
	for i, w := range y.Why {
		all[i] = "“" + settings.Name(w.Permission) + "”"
		if len(w.Found) > 0 {
			// ask.Visible marks its lines, and this is in one
			found := strings.ReplaceAll(strings.Join(w.Found, " and "), "\n", " ")
			all[i] = strings.TrimPrefix(ask.Visible(found), "> ") + " (" + all[i] + ")"
		}
	}
	last := len(all) - 1
	list := all[last]
	if last > 0 {
		list = strings.Join(all[:last], ", ") + " and " + list
	}
	return "\nIt asks because of " + list + "."
}

// fitting is what of the reasons can go in the message. A question is never held up by what is wrong with one.
func fitting(why []protocol.Why, exact string) []protocol.Why {
	list := []protocol.Why{}
	for _, w := range why {
		if len(list) == protocol.MaxWhy || slices.ContainsFunc(list, func(one protocol.Why) bool { return one.Permission == w.Permission }) {
			continue
		}
		found := []string{}
		for _, part := range w.Found {
			if len(found) < protocol.MaxFound && part != "" && utf8.ValidString(part) && utf8.RuneCountInString(part) <= protocol.MaxPart && strings.Contains(exact, part) {
				found = append(found, part)
			}
		}
		list = append(list, protocol.Why{Permission: w.Permission, Found: found})
	}
	return list
}

// Question is what the person at this computer reads. `whole` says that the command is in it. Without that, nobody can allow it with this question.
func (y Yours) Question() (q ask.Question, whole bool) {
	q = ask.Question{Title: fmt.Sprintf("Allow %s’s agent to push to main, or merge?", y.By), Text: y.About(), Yes: "Allow", No: "Don’t allow"}
	if y.Permission == protocol.AskedDeploy {
		q.Title = fmt.Sprintf("Allow %s’s agent to deploy?", y.By)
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
	q.ID, q.Exact = y.Request, whole
	if !whole {
		q.Yes = "Open CloudReady"
		q.Text += "\nThe command is too long to show it here. See all of it in CloudReady, or run: outpost approve"
	}
	answered := func(yes bool) {
		if yes && !whole {
			c.browse(c.config.Open, c.now().Server+"/app/"+a.product.ID+"/settings/outposts")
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
