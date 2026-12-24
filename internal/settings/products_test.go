package settings

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestInTheWay(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	home, _ = filepath.EvalSymlinks(home)
	at := func(name string) string {
		path := filepath.Join(home, filepath.FromSlash(name))
		os.MkdirAll(path, 0o700)
		return path
	}
	dev, blog := at("dev"), at("blog")
	at("dev/notes/more")
	s := Settings{CommonFolder: dev, Products: []Product{{ID: "shop", Name: "Shop"}, {ID: "blog", Name: "Blog", Folder: blog}, {ID: "notes", Name: "Notes"}}}
	worked := func(id string) string {
		return map[string]string{"notes": at("dev/notes/more"), "blog": at("dev/elsewhere")}[id]
	}
	const never, shared, always = "", "only when others use it", "always"
	for path, want := range map[string][2]string{
		at("blog"):           {always, "it is the one of Blog"},
		at("blog/posts"):     {always, "it is in ~/blog, where Blog is"},
		home:                 {always, "Blog is in it, in ~/blog"},
		dev:                  {always, "Notes is in it, in ~/dev/notes/more"},
		at("dev/notes"):      {always, "Notes is in it, in ~/dev/notes/more"},
		at("dev/shop"):       {shared, "it is in ~/dev, where Notes is"},
		at("products/shop"):  {never, ""},
		at("blog-of-others"): {never, ""}, // the start of the name isn't a folder around it
	} {
		for _, alone := range []bool{false, true} {
			err := s.InTheWay("shop", "Shop", path, alone, worked)
			refused := want[0] == always || want[0] == shared && alone
			if (err != nil) != refused || refused && !strings.Contains(err.Error(), strings.ReplaceAll(want[1], "/", string(filepath.Separator))) {
				t.Errorf("%s, alone: %v: %v", path, alone, err)
			}
		}
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(home, "link")
		os.Symlink(blog, link)
		if err := s.InTheWay("shop", "Shop", link, false, worked); err == nil {
			t.Error("a link to the folder of another product was taken")
		}
		if err := s.InTheWay("shop", "Shop", filepath.Join(link, "new"), false, worked); err == nil {
			t.Error("one that isn't there yet was taken, behind a link into the folder of another product")
		}
		// One that becomes a link later
		s.Give("shop", "Shop", at("products/shop"))
		if !s.Alone("shop") {
			t.Error("nobody else is there")
		}
		os.Remove(at("products/shop"))
		os.Symlink(at("blog/posts"), filepath.Join(home, "products", "shop"))
		if s.Alone("shop") {
			t.Error("it leads into the folder of another product")
		}
	}
}

func TestGive(t *testing.T) {
	s := Settings{CommonFolder: "/home/sam/dev", Products: []Product{{ID: "shop", Name: "Shop", Others: protocol.No}}}
	if p := s.Give("blog", "Blog", "/home/sam/blog"); p.Others != protocol.No || p.Folder != "/home/sam/blog" || s.CommonFolder == "" {
		t.Errorf("%+v", s)
	}
	if s.Give("shop", "Lumen Shop", "/home/sam/shop"); s.CommonFolder != "" || len(s.Products) != 2 || s.Products[0].Name != "Lumen Shop" {
		t.Errorf("%+v", s)
	}
}

func TestForget(t *testing.T) {
	const dev = "/home/sam/dev"
	s := Settings{CommonFolder: dev, Products: []Product{{ID: "shop", Name: "Shop"}, {ID: "notes", Name: "Notes"},
		{ID: "blog", Name: "Blog", Folder: "/home/sam/blog", Others: protocol.Yes}}}
	s.Forget("blog")
	s.Forget("shop")
	if folder, _ := s.FolderOf("blog"); s.Product("blog") != nil || folder != "" || s.Before("blog") != "/home/sam/blog" {
		t.Errorf("%+v", s)
	}
	s.Forget("notes")
	if s.Before("shop") != "" || s.Before("notes") != "" || s.CommonFolder != dev {
		t.Errorf("the folder of all is given to one of them: %+v", s)
	}
	s.Give("notes", "Notes", "/home/sam/notes")
	if s.Before("shop") != dev || s.Before("notes") != "" {
		t.Errorf("%+v", s)
	}
	if p := s.Give("blog", "Blog", "/home/sam/blog"); p.Others != protocol.No {
		t.Error("the yes for others is still there")
	}
	if s.Give("shop", "Shop", "/home/sam/shop"); s.CommonFolder != "" || len(s.Earlier) != 0 {
		t.Errorf("%+v", s)
	}
}
