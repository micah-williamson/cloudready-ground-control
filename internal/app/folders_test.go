package app

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// types gives a terminal in which someone types these lines, one for each question, and what they saw.
func types(lines ...string) (ask.Terminal, *bytes.Buffer) {
	shown := &bytes.Buffer{}
	return ask.Terminal{Open: func() (io.ReadWriteCloser, error) {
		line := ""
		if len(lines) > 0 {
			line, lines = lines[0]+"\n", lines[1:]
		}
		return struct {
			io.Reader
			io.Writer
			io.Closer
		}{strings.NewReader(line), shown, io.NopCloser(nil)}, nil
	}}, shown
}

func (r *trial) product(name string) settings.Product {
	r.t.Helper()
	s, err := r.Store.Load()
	if err != nil {
		r.t.Fatal(err)
	}
	if i := slices.IndexFunc(s.Products, func(p settings.Product) bool { return p.Name == name }); i >= 0 {
		return s.Products[i]
	}
	return settings.Product{}
}

func TestInstallForAProduct(t *testing.T) {
	if noSandbox() {
		t.Skip("nobody else can use it without a sandbox")
	}
	for answer, others := range map[ask.Answer]protocol.Agreed{ask.Yes: protocol.Yes, ask.Other: protocol.No} {
		r := set(t)
		r.server.KeyFor(fake.Shared)
		r.person.Answers <- answer
		said, err := r.install("--agent-limit", "7")
		if err != nil {
			t.Fatal(err)
		}
		shop := filepath.Join("~", "shop")
		want := ask.Question{Title: "Connect this computer to Shop?", Yes: "Connect", Other: "Only for me", No: "Don’t connect", Text: "The CloudReady account sam@example.com at " + r.server.URL +
			" can then start agents of the product Shop here, with the permissions you chose. They can open everything in " + shop + ". No other product can be in it.\n\n" +
			"4 people can use it, and whoever joins the product later. Their agents use your logins for Claude Code and Git."}
		if got := r.person.Asked()[0]; got != want {
			t.Errorf("%+v", got)
		}
		has(t, said, "Shop: "+shop)
		hello := r.server.Connected(1)
		if hello.AgentLimit != 7 || len(hello.Products) != 1 || hello.Products[0] != (protocol.ToldProduct{Product: fake.Product.ID, Folder: shop, Alone: true, Others: others}) {
			t.Errorf("%+v", hello)
		}
		fake.Never(t, "a second question", func() bool { return len(r.person.Asked()) > 1 })
		if s, _ := r.Store.Load(); s.CommonFolder != "" {
			t.Errorf("%+v", s)
		}
	}
	r := set(t)
	r.server.KeyFor(fake.Shared)
	r.person.Answers <- ask.No
	if _, err := r.install(); err == nil || r.server.Known() != "" {
		t.Error("connected after a no")
	}
}

func TestConnectInATerminal(t *testing.T) {
	r := set(t)
	if noSandbox() {
		t.Skip("nobody else can use it without a sandbox")
	}
	if _, err := r.do("connect"); err == nil {
		t.Error("nothing runs")
	}
	r.server.KeyFor(protocol.ForProduct{ID: fake.Product.ID, Name: "Shop", Others: protocol.Nobody})
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
	has(t, r.must("connect"), "Nothing waits for you")
	shop := protocol.ForProduct{ID: fake.Product.ID, Name: "Shop", Others: protocol.Nobody}
	blog := protocol.ForProduct{ID: "prod_blog", Name: "Blog", Others: protocol.Everyone, People: 4}
	r.server.Has(shop, blog)
	fake.Eventually(t, "it is asked", func() bool {
		return strings.Contains(r.must("status"), "Connect this computer to Blog? Run: outpost connect")
	})
	if _, err := r.do("connect"); err == nil || r.product("Blog").ID != "" {
		t.Error("connected without a terminal")
	}
	for _, lines := range [][]string{{""}, {"connect", ""}, {"connect", "later"}} {
		r.Terminal, _ = types(lines...)
		if _, err := r.do("connect"); err == nil || r.product("Blog").ID != "" {
			t.Errorf("connected after %q", lines)
		}
	}
	home, _ := os.UserHomeDir()
	os.Mkdir(filepath.Join(home, "shop", "blog"), 0o700)
	var shown *bytes.Buffer
	r.Terminal, shown = types("connect", "~/shop/blog", "~", "1")
	has(t, r.must("connect"), "Blog: "+filepath.Join("~", "products", "blog")+", also for others")
	has(t, shown.String(), "Type \"Connect\", \"Only for me\" or \"Don't connect\"", "4 people can use it", "New and empty", "it is in "+filepath.Join("~", "shop")+", where Shop is", "logins and settings")
	fake.Eventually(t, "the desktop doesn't ask any more", func() bool { return r.person.Open() == 0 })

	r.server.Has(shop, blog, protocol.ForProduct{ID: "prod_notes", Name: "Notes", Others: protocol.Nobody})
	fake.Eventually(t, "it is asked", func() bool { return strings.Contains(r.must("status"), "to Notes?") })
	r.Terminal, _ = types("don't connect")
	has(t, r.must("connect"), "isn't connected to Notes")
	fake.Eventually(t, "it leaves", func() bool {
		return slices.Contains(r.server.Got(), protocol.FromComputer(protocol.Leave{Product: "prod_notes"}))
	})
}

func TestFoldersInATerminal(t *testing.T) {
	r := set(t)
	home, _ := os.UserHomeDir()
	home, _ = filepath.EvalSymlinks(home)
	dev := filepath.Join(home, "dev")
	for _, name := range []string{"shop", "blog/posts", "notes"} {
		os.MkdirAll(filepath.Join(dev, name), 0o700)
	}
	if err := private.Folder(r.Store.Folder); err != nil {
		t.Fatal(err)
	}
	r.Store.Change(func(s *settings.Settings) error {
		s.CommonFolder, s.Runner = dev, fake.Runs.ID
		for _, name := range []string{"Shop", "Blog", "Notes"} {
			s.Products = append(s.Products, settings.Product{ID: "prod_" + strings.ToLower(name), Name: name, Others: protocol.No})
		}
		return nil
	})
	quote := func(name string) string { return strings.ReplaceAll(filepath.Join(dev, name), `\`, `\\`) }
	private.Write(r.Store.Projects(), []byte(`[{"product":"prod_shop","path":"`+quote("shop")+`"},{"product":"prod_blog","path":"`+quote("blog")+`"}]`))

	// An agent can run it, and only reads
	said := r.must("folders")
	has(t, said, "3 products are in "+filepath.Join("~", "dev"), "Shop: worked last in shop", "Notes: in "+filepath.Join("~", "dev"), "run this yourself in a terminal")

	var shown *bytes.Buffer
	r.Terminal, shown = types("1", "~/dev", "~/dev/blog", "1", "4")
	has(t, r.must("folders"), "Agents of Shop work in "+filepath.Join("~", "dev", "shop"), "Agents of others that run in the folder of before stop")
	has(t, shown.String(),
		"1  "+filepath.Join("~", "dev", "shop"), "2  "+filepath.Join("~", "products", "shop"), // what is there comes first, then a new one
		filepath.Join("~", "dev")+" can’t be the folder of Shop: Blog is in it, in "+filepath.Join("~", "dev", "blog"),
		filepath.Join("~", "dev", "blog")+" can’t be the folder of Shop: Blog is in it", "2 products are in")
	if p := r.product("Shop"); p.Folder != filepath.Join(dev, "shop") {
		t.Errorf("%+v", p)
	}
	if s, _ := r.Store.Load(); s.Alone("prod_shop") || s.CommonFolder != dev {
		t.Error("the others can still open it, so nobody else can use it yet")
	}
	// A new one, and then the last in the folder of all
	r.Terminal, _ = types("3", "1", "2", "~/dev/blog", "4")
	r.must("folders")
	s, _ := r.Store.Load()
	if s.CommonFolder != "" || !s.Alone("prod_shop") || r.product("Notes").Folder != filepath.Join(home, "products", "notes") || r.product("Blog").Folder != filepath.Join(dev, "blog") {
		t.Errorf("%+v", s)
	}
	// Nothing was moved
	if _, err := os.Stat(filepath.Join(dev, "blog", "posts")); err != nil {
		t.Error(err)
	}
	if _, err := r.do("folder", "~/dev/notes"); err == nil || !strings.Contains(err.Error(), "--product") {
		t.Error(err)
	}
	r.person.Answers <- ask.Yes
	has(t, r.must("folder", "--product", "notes", "~/dev/notes"), "Agents of Notes work in "+filepath.Join("~", "dev", "notes"))
	if _, err := r.do("folder", "~/dev/notes", "--product", "nothing"); err == nil {
		t.Error("there is no such product")
	}
}
