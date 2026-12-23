package control

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/oknormal/cloudready-ground-control/internal/ask"
	"github.com/oknormal/cloudready-ground-control/internal/protocol"
	"github.com/oknormal/cloudready-ground-control/internal/settings"
)

// FolderQuestion is what the person agrees to when they change the folder. It says what agents can open then.
func FolderQuestion(now settings.Settings, folder string, noSandbox bool) ask.Question {
	text := fmt.Sprintf("Agents for all of your products can then open everything in %s, including keys in files such as .env.", settings.Show(folder))
	switch {
	case noSandbox:
		text += " There is no sandbox on this system, so they can open whatever you can."
	case now.Sandbox == protocol.SandboxOff:
		text += " The sandbox is off, so they can open whatever you can."
	default:
		var in []string
		for _, login := range now.LoginsIn(folder) {
			in = append(in, settings.Show(login))
		}
		if len(in) > 0 {
			text += fmt.Sprintf(" Logins that you opened for deploying are in it, so agents can read them at any time: %s.", strings.Join(in, ", "))
		}
	}
	return ask.Question{Title: "Change the folder?", Text: text, Yes: "Change", No: "Cancel"}
}

// Picker is the folder question of the system, which starts at `from`. It gives nothing when the person closed it, or when the system has none and
// it said how to change the folder instead.
type Picker func(ctx context.Context, from string) (string, error)

// ChooseFolder lets the person choose another folder, from the menu. While that is under way, it does nothing.
func (c *Control) ChooseFolder(pick Picker) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ending || c.choosing {
		return
	}
	c.choosing = true
	c.working.Go(func() {
		for c.chooseFolder(pick) {
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.choosing = false
	})
}

// chooseFolder asks once, and says whether to ask again.
func (c *Control) chooseFolder(pick Picker) bool {
	before := c.now().Folder
	chosen, err := pick(c.life, before)
	if err != nil {
		c.log("The folder can't be asked for here: %v. Run \"ground-control folder <path>\"", err)
		return false
	}
	if chosen == "" || c.life.Err() != nil {
		return false
	}
	folder, err := c.config.Store.Usable(chosen, c.config.Programs...)
	if err == nil && c.config.Repositories != nil {
		_, err = c.config.Repositories(c.life, folder)
	}
	if err != nil {
		c.log("The folder wasn't changed: %v", err)
		first, size := utf8.DecodeRuneInString(err.Error())
		answer, _ := c.config.Desktop.Ask(c.life, ask.Question{
			Title: "That folder can't be used", Text: string(unicode.ToUpper(first)) + err.Error()[size:] + ".", Yes: "Choose another", No: "Cancel",
		})
		return answer == ask.Yes
	}
	if folder == before {
		return false
	}
	answer, err := c.config.Desktop.Ask(c.life, FolderQuestion(c.now(), folder, c.config.NoSandbox))
	if err != nil {
		c.log("The folder wasn't changed, because it can't be confirmed here: %v. Run \"ground-control folder <path>\"", err)
	}
	if answer == ask.Yes { // a failure is in the log
		c.Change("the folder is "+settings.Show(folder)+", in the menu", func(s *settings.Settings) error {
			s.Folder = folder
			return nil
		})
	}
	return false
}
