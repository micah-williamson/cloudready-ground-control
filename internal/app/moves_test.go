package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestMoveProjectsInATerminal(t *testing.T) {
	r := set(t)
	home, err := filepath.EvalSymlinks(os.Getenv("HOME"))
	if err != nil {
		t.Fatal(err)
	}
	dev, fresh := filepath.Join(home, "dev"), filepath.Join(home, "products", "shop")
	for _, name := range []string{"shop", "garden", "notes"} {
		if out, err := exec.Command("git", "init", "-q", filepath.Join(dev, name)).CombinedOutput(); err != nil {
			t.Skipf("%v: %s", err, out)
		}
	}
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Store.Change(func(s *settings.Settings) error {
		s.CommonFolder = dev
		s.Products = []settings.Product{{ID: fake.Product.ID, Name: "Shop", Others: protocol.No}, {ID: "prod_garden", Name: "Garden", Others: protocol.No}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.server.Has(protocol.ForProduct{ID: fake.Product.ID, Name: "Shop", Others: protocol.Nobody}, protocol.ForProduct{ID: "prod_garden", Name: "Garden", Others: protocol.Nobody})
	r.must("stop")
	r.service.over.Wait()
	r.must("start")
	in := func(folder, name string) bool {
		_, err := os.Stat(filepath.Join(folder, name, ".git"))
		return err == nil
	}

	// An agent has no terminal, so it can only look
	if r.must("folders"); !in(dev, "shop") {
		t.Error("moved")
	}

	// "later" changes nothing, and the new folder is gone again
	terminal, shown := types("1", "1", "later", "3")
	r.Terminal = terminal
	r.must("folders")
	has(t, shown.String(), "Move the projects of Shop?", "Nothing moves before you type", "1  [x] shop", "2  [ ] garden: Seems to belong to Garden", "3  [ ] notes: Not sure whose this is", "old paths")
	if _, err := os.Stat(fresh); err == nil || r.product("Shop").Folder != "" || !in(dev, "shop") {
		t.Error("something changed")
	}

	// One more is chosen, and both move. Then it is undone
	r.Terminal, shown = types("1", "1", "3", "move", "4")
	said := r.must("folders")
	if !in(fresh, "shop") || !in(fresh, "notes") || !in(dev, "garden") || r.product("Shop").Folder != fresh {
		t.Errorf("%s\n%s", shown, said)
	}
	has(t, said, "Moved to "+settings.Show(fresh)+": shop, notes")
	has(t, shown.String(), "Undo: move shop, notes of Shop back to "+settings.Show(dev))
	r.Terminal, shown = types("3", "move back", "3")
	has(t, r.must("folders"), "Moved back to")
	if !in(dev, "shop") || !in(dev, "notes") || r.product("Shop").Folder != "" {
		t.Errorf("%s", shown)
	}

	// What is in the way is said, and closing that changes nothing
	os.MkdirAll(filepath.Join(fresh, "shop"), 0o755)
	r.Terminal, shown = types("1", fresh, "move", "close", "3")
	r.must("folders")
	has(t, shown.String(), "Nothing was moved", "There is something in")
	if !in(dev, "shop") || r.product("Shop").Folder != "" {
		t.Error("something changed")
	}
	os.Remove(filepath.Join(fresh, "shop"))

	// Without the program that runs, the folder can still be given
	r.must("stop")
	r.service.over.Wait()
	r.Terminal, _ = types("1", fresh, "3")
	has(t, r.must("folders"), "no projects can move along")
	if !in(dev, "shop") || r.product("Shop").Folder != fresh || strings.Contains(r.must("status"), "partly") {
		t.Error("it moved")
	}
}
