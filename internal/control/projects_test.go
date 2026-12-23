package control

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/oknormal/cloudready-ground-control/internal/private"
)

func TestTheListOfProjectsHasALimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings", "projects.json")
	if err := private.Folder(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	p, err := recallProjects(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range mostProjects + 3 {
		p.all = append(p.all, project{fmt.Sprint("prod_", i), "/dev/x"})
	}
	if err := p.set("prod_0", "/dev/y"); err != nil {
		t.Fatal(err)
	}
	p, err = recallProjects(path)
	if err != nil || len(p.all) != mostProjects || p.of("prod_0") != "/dev/y" || p.of("prod_1") != "" || p.of(fmt.Sprint("prod_", mostProjects+2)) == "" {
		t.Errorf("%d, %v", len(p.all), err)
	}
}

func TestPlainNames(t *testing.T) {
	for name, want := range map[string]string{"Ground Control": "groundcontrol", "ground-control": "groundcontrol", "Shop_2": "shop2", "Büro": "büro", "—": ""} {
		if got := plain(name); got != want {
			t.Errorf("%q is %q", name, got)
		}
	}
}
