package control

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Joining is a product about which the person at this computer has to decide something: whether it is connected at all, or whether others can use it here.
// Until they said yes, nothing starts for it. It is only kept while Outpost runs, so an open question comes again after that.
type Joining struct {
	Product string `json:"product"` // its id
	Name    string `json:"name"`
	// Connected says that it is connected already, and that this is only about others.
	Connected bool            `json:"connected"`
	Others    protocol.Wanted `json:"others"`
	People    int             `json:"people"`
	// Refused says that they said "Only for me" before. It doesn't come up by itself then, and only when they want to answer again.
	Refused bool `json:"refused"`
	// Folder says that it has one of its own already, which others can use.
	Folder bool `json:"folder"`
}

// Question is what the person reads. With `others`, Yes lets others use it.
func (j Joining) Question(s settings.Settings, noSandbox bool) (q ask.Question, others bool) {
	others = j.Others != protocol.Nobody && !noSandbox
	if j.Connected {
		q = ask.Question{Title: fmt.Sprintf("Let others use this computer for %s?", j.Name), Yes: "Let them use it", No: "Only for me"}
	} else {
		q = ask.Question{Title: fmt.Sprintf("Connect this computer to %s?", j.Name), Yes: "Connect", No: "Don’t connect",
			Text: fmt.Sprintf("Agents of the product %s can then run here.", j.Name)}
		if others {
			q.Other = "Only for me"
		}
	}
	if text := WhoElse(j.Others, j.People, s.Sandbox, noSandbox); text != "" {
		if q.Text != "" {
			q.Text += "\n\n"
		}
		q.Text += text
	}
	return q, others
}

// WhoElse says who else could use this computer, and what of it, or nothing when nobody can.
func WhoElse(others protocol.Wanted, people int, sandbox protocol.Sandbox, noSandbox bool) string {
	switch {
	case others == protocol.Nobody || others == "":
		return ""
	case noSandbox:
		return "Others can’t use it, because there is no sandbox on this system."
	}
	who := fmt.Sprintf("%d people can use it", people)
	switch {
	case people == 1:
		who = "1 person can use it"
	case people == 0 && others == protocol.Everyone:
		who = "Whoever joins the product can use it"
	}
	if others == protocol.Everyone && people > 0 {
		who += ", and whoever joins the product later"
	}
	text := who + ". Their agents use your logins for Claude Code and Git."
	if sandbox == protocol.SandboxOff {
		text += " That starts once the sandbox is on. It is off now."
	}
	return text
}

// joining is what there is to decide about a product that CloudReady named, or nil.
func (c *Control) joining(one protocol.ForProduct) *Joining {
	j := &Joining{Product: one.ID, Name: one.Name, Others: one.Others, People: one.People}
	p := c.settings.Product(one.ID)
	if p == nil {
		return j
	}
	if one.Others == protocol.Nobody || p.Others == protocol.Yes || c.config.NoSandbox {
		return nil
	}
	j.Connected, j.Refused, j.Folder = true, p.Refused, c.settings.Alone(p.ID)
	return j
}

// open are all of them, in the order of CloudReady.
func (c *Control) open() []Joining {
	list := []Joining{}
	if c.broken != nil {
		return list
	}
	for _, one := range c.wanted {
		if c.left[one.ID] {
			continue
		}
		if j := c.joining(one); j != nil {
			list = append(list, *j)
		}
	}
	return list
}

func (c *Control) openOf(product string) *Joining {
	list := c.open()
	if i := slices.IndexFunc(list, func(j Joining) bool { return j.Product == product }); i >= 0 {
		return &list[i]
	}
	return nil
}

var errAnswered = errors.New("that doesn't wait for an answer any more")

// Agreed is the yes of the person at this computer to a Joining.
type Agreed struct {
	// About is what they read, which is all that it counts for.
	About Joining `json:"about"`
	// Others says that others can use it too, and not only them.
	Others bool `json:"others"`
	// Folder is what Folders gave, or empty for a product that has one.
	Folder string `json:"folder"`
}

// Connect does what they agreed to: all of it, or nothing.
func (c *Control) Connect(yes Agreed) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.read()
	product, folder, asked := yes.About.Product, yes.Folder, yes.About.Others != protocol.Nobody
	j := c.openOf(product)
	if j == nil || j.Connected != yes.About.Connected || yes.Others && (!asked || j.Others == protocol.Nobody || c.config.NoSandbox) {
		return errAnswered
	}
	others := yes.Others
	f := c.folders()
	if folder != "" {
		if found, err := c.config.Store.Usable(folder, c.config.Programs...); err != nil {
			return err
		} else {
			folder = found
		}
	}
	now, err := c.config.Store.Change(func(s *settings.Settings) error {
		p := s.Product(product)
		if folder == "" && (p == nil || others && !s.Alone(product)) {
			return fmt.Errorf("%s needs a folder of its own", j.Name)
		}
		if folder != "" {
			if err := s.InTheWay(product, j.Name, folder, true, f.worked()); err != nil {
				return err
			}
			p = s.Give(product, j.Name, folder)
		}
		p.Others, p.Refused = protocol.No, !others && asked
		if others {
			p.Others = protocol.Yes
		}
		return nil
	})
	if err != nil {
		c.log("%s wasn't connected: %v", j.Name, err)
		return err
	}
	c.settings = now
	who := "only for who runs this computer"
	if others {
		who = "also for others"
	}
	where, _ := now.FolderOf(product)
	c.log("Agreed on this computer to %s, %s, in %s", j.Name, who, settings.Show(where))
	c.decided(product)
	return nil
}

// Leave is "Don't connect", or the end of a product that was connected: its agents here stop, and it is forgotten. Its folder stays as it is.
func (c *Control) Leave(product string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.read()
	if c.settings.Product(product) == nil && c.openOf(product) == nil {
		return errAnswered
	}
	if err := c.forget(product); err != nil {
		return err
	}
	c.log("%s isn't connected to this computer any more", product)
	c.left[product] = true
	c.out.Put(protocol.Leave{Product: product})
	c.decided(product)
	return nil
}

// forget stops the agents of products, and takes those out of the settings.
func (c *Control) forget(products ...string) error {
	for _, a := range c.live {
		if slices.Contains(products, a.product.ID) && a.ctx.Err() == nil {
			c.log("Stopping %s: this computer isn't connected to that product any more", a.about())
			a.stop()
		}
	}
	if !slices.ContainsFunc(products, func(id string) bool { return c.settings.Product(id) != nil }) {
		return nil
	}
	now, err := c.config.Store.Change(func(s *settings.Settings) error {
		s.Products = slices.DeleteFunc(s.Products, func(p settings.Product) bool { return slices.Contains(products, p.ID) })
		return nil
	})
	if err != nil {
		c.log("The settings couldn't be changed: %v", err)
		return err
	}
	c.settings = now
	return nil
}

// decided takes the question about a product away, wherever it was answered, and tells CloudReady.
func (c *Control) decided(product string) {
	if c.asked == product {
		c.unask()
	}
	delete(c.closed, product)
	c.tellProducts()
	c.tell()
}

// askOpen puts the open questions on the desktop, one after the other. One that was closed stays away until AskProducts.
func (c *Control) askOpen() {
	if c.asks || c.ending {
		return
	}
	c.asks = true
	c.working.Go(func() {
		for c.askNext() {
		}
	})
}

// AskProducts brings all questions about products back, such as after they were closed.
func (c *Control) AskProducts() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.closed)
	c.askOpen()
}

// askNext asks one, and says whether there can be another.
func (c *Control) askNext() bool {
	c.mu.Lock()
	list := slices.DeleteFunc(c.open(), func(j Joining) bool { return j.Refused || c.closed[j.Product] })
	if len(list) == 0 || c.life.Err() != nil {
		c.asks, c.asked = false, ""
		c.mu.Unlock()
		return false
	}
	j := list[0]
	ctx, over := context.WithCancel(c.life)
	c.asked, c.askedOthers, c.unask = j.Product, j.Others, over
	c.mu.Unlock()
	defer over()

	answered := c.askProduct(ctx, j)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = ""
	if !answered && ctx.Err() == nil {
		c.closed[j.Product] = true
	}
	return true
}

// askProduct asks all that there is to know about one, and says whether that was answered.
func (c *Control) askProduct(ctx context.Context, j Joining) bool {
	q, others := j.Question(c.now(), c.config.NoSandbox)
	answer, err := c.config.Desktop.Ask(ctx, q)
	if err != nil && ctx.Err() == nil {
		c.log("The question about %s can't be shown on the desktop: %v. Run \"outpost connect\" to answer it", j.Name, err)
	}
	if err != nil || answer == ask.None || ctx.Err() != nil {
		return false
	}
	switch {
	case answer == ask.No && !j.Connected:
		return c.Leave(j.Product) == nil
	case answer != ask.Yes:
		others = false
	}
	folder, undo := "", func() {}
	if !j.Connected || others && !j.Folder {
		if folder, undo = c.asksFolder(ctx, j.Product, j.Name, true); folder == "" {
			return false
		}
	}
	if err := c.Connect(Agreed{About: j, Others: others, Folder: folder}); err != nil {
		undo()
		return false
	}
	return true
}

// nothingOpen takes all questions about products away.
func (c *Control) nothingOpen() {
	c.wanted = nil
	clear(c.left)
	clear(c.closed)
	if c.asked != "" {
		c.unask()
	}
	c.tell()
}

// askLimit asks how many agents can be here at a time, because someone pressed that in CloudReady. Only what they press here changes it.
func (c *Control) askLimit() {
	if c.ending || c.limiting {
		return
	}
	c.limiting = true
	now := c.settings.AgentLimit
	c.working.Go(func() {
		defer func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.limiting = false
		}()
		q := ask.Question{Title: "How many agents can run at a time?", Text: fmt.Sprintf("It is %d now, for yours and those of others together.", now),
			No: fmt.Sprintf("Keep %d", now)}
		more, most := min(now+5, protocol.MaxAgentLimit), min(now+10, protocol.MaxAgentLimit)
		if more == now {
			q.Text, q.Yes, q.No = fmt.Sprintf("It is %d, which is the most.", now), "OK", "Close"
		} else {
			q.Yes = fmt.Sprintf("Allow %d", more)
		}
		if most > more {
			q.Other = fmt.Sprintf("Allow %d", most)
		}
		answer, err := c.config.Desktop.Ask(c.life, q)
		if err != nil && c.life.Err() == nil {
			c.log("The number of agents can't be asked for on the desktop: %v. Run \"outpost permissions --agent-limit <number>\"", err)
		}
		switch {
		case err != nil || answer != ask.Yes && answer != ask.Other || more == now:
			return
		case answer == ask.Other:
			more = most
		}
		c.Change(fmt.Sprintf("up to %d agents at a time", more), func(s *settings.Settings) error { // a failure is in the log
			s.AgentLimit = more
			return nil
		})
	})
}
