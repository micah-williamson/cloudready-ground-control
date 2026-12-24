package control

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// meet is what CloudReady says about this computer at the start of a connection.
func (c *Control) meet(as protocol.Connected) {
	before := c.runner
	c.runner, c.called = as.Runner, as.Name
	if kept := c.settings.Runner; kept != "" && kept != as.Runner && before != as.Runner {
		c.log("CloudReady says that someone else runs this computer now. No agent starts until you log out and in again")
	}
	c.stopOthers()
	c.tell()
}

// has is what CloudReady says about the products of this computer. It only names them: what opens anything is in the settings.
func (c *Control) has(all []protocol.ForProduct) {
	c.read()
	if c.broken != nil {
		return
	}
	now := c.settings
	now.Products = slices.Clone(now.Products)
	// After the update to a folder for each product, those that were here before go on in the one folder of all
	before := untold(now)
	if now.Runner == "" {
		now.Runner = c.runner
	}
	for _, one := range all {
		if p := now.Product(one.ID); p != nil {
			p.Name = one.Name
		} else if before {
			now.Products = append(now.Products, settings.Product{ID: one.ID, Name: one.Name, Others: protocol.No})
		}
	}
	if !reflect.DeepEqual(now, c.settings) {
		found, err := c.config.Store.Change(func(s *settings.Settings) error {
			s.Runner, s.Products = now.Runner, now.Products
			return nil
		})
		if err != nil { // the agents of the runner go on without it, and those of others need what is in the file
			c.log("The settings couldn't be changed: %v", err)
			return
		}
		c.settings = found
	}
	c.tellProducts()
	c.tell()
}

// untold says that these settings are from before there were folders for products, and that no CloudReady has named the products since.
func untold(s settings.Settings) bool {
	return s.Runner == "" && len(s.Products) == 0 && s.CommonFolder != ""
}

// products are what CloudReady hears about those that are here.
func (c *Control) products() []protocol.ToldProduct {
	list := []protocol.ToldProduct{}
	for _, p := range c.settings.Products {
		one := protocol.ToldProduct{Product: p.ID, Others: p.Others, Alone: c.settings.Alone(p.ID)}
		if folder, _ := c.settings.FolderOf(p.ID); folder != "" {
			one.Folder = settings.Show(folder)
		}
		list = append(list, one)
	}
	return list
}

// tellProducts says it when that is different.
func (c *Control) tellProducts() {
	if now := c.products(); c.speaks >= protocol.Sharing && !slices.Equal(now, c.told) {
		c.told = now
		c.out.Put(protocol.ProductsHere{Products: now})
	}
}

// onlyProducts says whether nothing else is different.
func onlyProducts(a, b settings.Settings) bool {
	if reflect.DeepEqual(a, b) {
		return false
	}
	a.Products, b.Products = nil, nil
	return reflect.DeepEqual(a, b)
}

// folderOf is where the agents of a product work, and whether that is only for this product.
func (c *Control) folderOf(product string) (string, bool) {
	if c.settings.Product(product) == nil && (c.speaks < protocol.Sharing || untold(c.settings)) { // nobody could say yet which products there are
		return c.settings.CommonFolder, false
	}
	return c.settings.FolderOf(product)
}

// settingsFor are those that an agent starts with. With `by`, it is one of someone else.
func (c *Control) settingsFor(by string) settings.Settings {
	if by != "" {
		return c.settings.ForOthers()
	}
	return c.settings
}

// shared says why no agent of someone else can work on a product here, or nothing. It looks at how the folders are now.
func (c *Control) shared(product string) error {
	s := c.settings
	p := s.Product(product)
	switch {
	case s.Runner == "" || s.Runner != c.runner:
		return errors.New("it isn't sure who runs this computer")
	case p == nil:
		return errors.New("this computer isn't connected to that product")
	case p.Others != protocol.Yes:
		return fmt.Errorf("nobody at this computer agreed to agents of others for %s", p.Name)
	case c.sandbox(s) != protocol.SandboxOn:
		return errors.New("agents of others need the sandbox")
	case p.Folder == "":
		return fmt.Errorf("%s has no folder of its own", p.Name)
	}
	if other := s.Beside(product); other != nil {
		return fmt.Errorf("the folder of %s is that of %s too, or one of them is in the other", p.Name, other.Name)
	}
	if found, err := c.config.Store.Usable(p.Folder, c.config.Programs...); err != nil {
		return err
	} else if found != p.Folder {
		return fmt.Errorf("%s leads somewhere else now", settings.Show(p.Folder))
	}
	return nil
}

// stopOthers stops the agents of others that couldn't start any more as they are. Those of the runner keep what they started with.
func (c *Control) stopOthers() {
	for _, a := range c.live {
		if a.by == "" || a.ctx.Err() != nil {
			continue
		}
		err := c.shared(a.product.ID)
		if folder, _ := c.folderOf(a.product.ID); err == nil && folder != a.folder {
			err = fmt.Errorf("%s has another folder now", a.product.Name)
		}
		if err != nil {
			c.log("Stopping %s: %v", a.about(), err)
			a.stop()
		}
	}
}
