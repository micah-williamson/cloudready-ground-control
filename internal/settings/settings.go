// Package settings has what the person chose. It is in a file on this computer, and nothing that CloudReady sends can change it.
package settings

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/micah-williamson/cloudready-ground-control/internal/filter"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
)

// Server is where CloudReady is, unless the person chose another one, such as their own.
const Server = "https://cloudready.dev"

const (
	version      = 1
	usualAgents  = 6
	mostProducts = 200
	mostFolders  = 20
	mostWebsites = 1000
)

// MostAgents is the highest number of agents that someone can set.
const MostAgents = 50

// Settings are all of it.
type Settings struct {
	Version int `json:"version"`
	// Server is the address of CloudReady. It never comes from a message.
	Server string `json:"server"`
	// Account that this computer is connected to, as the person saw it when they agreed.
	Account     string               `json:"account"`
	Permissions protocol.Permissions `json:"permissions"`
	// What the window reaches that an agent can open to show its page. CloudReady isn't told.
	BrowserLocalhost protocol.Permission `json:"browserLocalhost"`
	BrowserInternet  protocol.Permission `json:"browserInternet"`
	Sandbox          protocol.Sandbox    `json:"sandbox"`
	// Websites are what agents reach with "Only these websites", as filter.Entry gives them. CloudReady isn't told.
	Websites []string `json:"websites"`
	// MostAgents is how many can be there at the same time.
	MostAgents int       `json:"mostAgents"`
	Products   []Product `json:"products"`
}

// Only for BrowserLocalhost: the ports of the agent itself, or those of everything on this computer, such as a database.
const (
	OwnPorts protocol.Permission = "own-ports"
	AllPorts protocol.Permission = "all"
)

// Product has the folders that its agents get at. They start in the first.
type Product struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Folders []string `json:"folders"`
	// Logins are files or folders that agents of this product may read for deploying, as Store.Login gives them. CloudReady isn't told.
	Logins []string `json:"logins,omitempty"`
}

// Choice is one permission: how the person sets it, and what it can be.
type Choice struct {
	Flag   string
	Label  string
	Menu   string // the shorter label in the menu of the icon
	Values []protocol.Permission
	// Default is what it is when nobody chose.
	Default protocol.Permission
	of      func(*Settings) *protocol.Permission
}

var all = []protocol.Permission{protocol.Allow, protocol.Ask, protocol.Never}

// Choices are the permissions in the order in which people see them. By default everything that a normal task needs is allowed, and only what goes
// live is off.
var Choices = []Choice{
	{"new-chat", "Start an agent for a new chat", "Start an agent for a new chat", []protocol.Permission{protocol.Allow, protocol.Ask}, protocol.Allow,
		func(s *Settings) *protocol.Permission { return &s.Permissions.NewChat }},
	{"edit", "Read and edit files in the project folder", "Read and edit files in the folder", all, protocol.Allow,
		func(s *Settings) *protocol.Permission { return &s.Permissions.Edit }},
	{"commit", "Create branches and commits", "Create branches and commits", all, protocol.Allow,
		func(s *Settings) *protocol.Permission { return &s.Permissions.Commit }},
	{"pull-request", "Push branches and create pull requests", "Push branches and create pull requests", all, protocol.Allow,
		func(s *Settings) *protocol.Permission { return &s.Permissions.PullRequest }},
	{"commands", "Run commands, such as tests", "Run commands", all, protocol.Allow,
		func(s *Settings) *protocol.Permission { return &s.Permissions.Commands }},
	{"push-main", "Push to main or master, and merge", "Push to main or master, and merge", all, protocol.Never,
		func(s *Settings) *protocol.Permission { return &s.Permissions.PushMain }},
	{"deploy", "Deploy", "Deploy", all, protocol.Never,
		func(s *Settings) *protocol.Permission { return &s.Permissions.Deploy }},
	// From here on they are part of the sandbox. When that is off, nothing enforces them.
	{"internet", "Agent's internet, such as for packages and GitHub", "Agent’s internet", []protocol.Permission{protocol.Allow, protocol.Listed, protocol.Never},
		protocol.Allow, func(s *Settings) *protocol.Permission { return &s.Permissions.Internet }},
	{"browser-localhost", "Browser that agents can open: localhost", "Browser, localhost", []protocol.Permission{protocol.Never, OwnPorts, AllPorts}, OwnPorts,
		func(s *Settings) *protocol.Permission { return &s.BrowserLocalhost }},
	{"browser-internet", "Browser that agents can open: public internet", "Browser, public internet", []protocol.Permission{protocol.Never, protocol.Ask, protocol.Allow},
		protocol.Never, func(s *Settings) *protocol.Permission { return &s.BrowserInternet }},
}

// InSandbox says that the choice doesn't count when the sandbox is off.
func (c Choice) InSandbox() bool {
	return c.Flag == "internet" || strings.HasPrefix(c.Flag, "browser-")
}

// Word is what people see for a value.
func (c Choice) Word(value protocol.Permission) string {
	switch value {
	case protocol.Allow:
		if c.Flag == "browser-internet" {
			return "Allow (dangerous)"
		}
		return "Allow"
	case protocol.Ask:
		return "Ask"
	case protocol.Listed:
		return "Only these websites"
	case OwnPorts:
		return "Its own ports"
	case AllPorts:
		return "All (dangerous)"
	}
	return "Never"
}

// Get says what it is set to.
func (c Choice) Get(s Settings) protocol.Permission { return *c.of(&s) }

// Set changes it, and refuses a value that it can't have.
func (c Choice) Set(s *Settings, value string) error {
	if !slices.Contains(c.Values, protocol.Permission(value)) {
		return fmt.Errorf("--%s can be %s", c.Flag, c.Words())
	}
	*c.of(s) = protocol.Permission(value)
	return nil
}

// Words are the values that the flag can have.
func (c Choice) Words() string {
	words := make([]string, len(c.Values))
	for i, v := range c.Values {
		words[i] = string(v)
	}
	return strings.Join(words, ", ")
}

// SetSandbox turns the sandbox on or off.
func (s *Settings) SetSandbox(value string) error {
	if value != string(protocol.SandboxOn) && value != string(protocol.SandboxOff) {
		return errors.New("--sandbox can be on, off")
	}
	s.Sandbox = protocol.Sandbox(value)
	return nil
}

// Defaults are the settings when nobody chose anything.
func Defaults() Settings {
	s := Settings{Version: version, Server: Server, Sandbox: protocol.SandboxOn, MostAgents: usualAgents, Products: []Product{},
		Websites: slices.Clone(filter.Start)}
	for _, c := range Choices {
		*c.of(&s) = c.Default
	}
	return s
}

// AddWebsite puts what the person typed on the list, and gives it as it is there. Adding it again changes nothing.
func (s *Settings) AddWebsite(text string) (string, error) {
	entry, err := filter.Entry(text)
	if err != nil || slices.Contains(s.Websites, entry) {
		return entry, err
	}
	if len(s.Websites) == mostWebsites {
		return "", fmt.Errorf("there can't be more than %d websites", mostWebsites)
	}
	s.Websites = append(s.Websites, entry)
	return entry, nil
}

// RemoveWebsite takes one off the list.
func (s *Settings) RemoveWebsite(text string) (string, error) {
	entry, err := filter.Entry(text)
	if err != nil {
		return "", err
	}
	i := slices.Index(s.Websites, entry)
	if i < 0 {
		return "", fmt.Errorf("%s isn't on the list", entry)
	}
	s.Websites = slices.Delete(s.Websites, i, i+1)
	return entry, nil
}

// Product finds one by its id.
func (s Settings) Product(id string) (Product, bool) {
	i := slices.IndexFunc(s.Products, func(p Product) bool { return p.ID == id })
	if i < 0 {
		return Product{}, false
	}
	return s.Products[i], true
}

// At finds the product that a folder belongs to.
func (s Settings) At(folder string) (Product, bool) {
	folder = resolved(folder)
	i := slices.IndexFunc(s.Products, func(p Product) bool {
		return slices.ContainsFunc(p.Folders, func(one string) bool { return inside(one, folder) })
	})
	if i < 0 {
		return Product{}, false
	}
	return s.Products[i], true
}

// Tie adds a folder to a product.
func (s *Settings) Tie(product protocol.Product, folder string) error {
	i := slices.IndexFunc(s.Products, func(p Product) bool { return p.ID == product.ID })
	if i < 0 {
		if len(s.Products) == mostProducts {
			return fmt.Errorf("there can't be more than %d products", mostProducts)
		}
		s.Products = append(s.Products, Product{ID: product.ID})
		i = len(s.Products) - 1
	}
	p := &s.Products[i]
	p.Name = product.Name
	if slices.Contains(p.Folders, folder) {
		return nil
	}
	if len(p.Folders) == mostFolders {
		return fmt.Errorf("a product can't have more than %d folders", mostFolders)
	}
	p.Folders = append(p.Folders, folder)
	return nil
}

var idForm = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

func (s Settings) check() error {
	if s.Version != version {
		return fmt.Errorf("version is %d, and this Ground Control knows %d", s.Version, version)
	}
	if err := CheckServer(s.Server); err != nil {
		return err
	}
	for _, c := range Choices {
		if !slices.Contains(c.Values, c.Get(s)) {
			return fmt.Errorf("%q has to be %s", c.Label, c.Words())
		}
	}
	if s.Sandbox != protocol.SandboxOn && s.Sandbox != protocol.SandboxOff {
		return errors.New("sandbox has to be on or off")
	}
	if len(s.Websites) > mostWebsites {
		return errors.New("there are too many websites")
	}
	for _, w := range s.Websites {
		if entry, err := filter.Entry(w); err != nil {
			return err
		} else if entry != w {
			return fmt.Errorf("the website %q has to be written as %q", w, entry)
		}
	}
	if s.MostAgents < 1 || s.MostAgents > MostAgents {
		return fmt.Errorf("mostAgents has to be from 1 to %d", MostAgents)
	}
	if len(s.Products) > mostProducts {
		return errors.New("there are too many products")
	}
	for i, p := range s.Products {
		if !idForm.MatchString(p.ID) {
			return errors.New("the id of a product doesn't fit")
		}
		if slices.ContainsFunc(s.Products[:i], func(other Product) bool { return other.ID == p.ID }) {
			return fmt.Errorf("product %s is there twice", p.ID)
		}
		if len(p.Folders) < 1 || len(p.Folders) > mostFolders {
			return fmt.Errorf("product %s has to have 1 to %d folders", p.ID, mostFolders)
		}
		for _, folder := range p.Folders {
			if !filepath.IsAbs(folder) {
				return fmt.Errorf("%q has to be a full path", folder)
			}
		}
		if err := checkLogins(p); err != nil {
			return err
		}
	}
	return nil
}

// CheckServer refuses an address that would send the credential without encryption, except to this computer.
func CheckServer(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("the server has to be an address such as " + Server)
	}
	here := u.Hostname() == "localhost"
	if ip := net.ParseIP(u.Hostname()); ip != nil {
		here = ip.IsLoopback()
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && here) {
		return errors.New("the server has to start with https://")
	}
	return nil
}
