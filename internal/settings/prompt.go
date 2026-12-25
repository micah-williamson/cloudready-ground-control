package settings

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// tidy makes the line breaks of Windows those of all others, and takes blank lines at both ends away. Only white space is the same as nothing.
func tidy(text string) string {
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text), "\n")
	blank := func(line string) bool { return strings.TrimSpace(line) == "" }
	for len(lines) > 0 && blank(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && blank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// SetPrompt changes what the person tells every agent here. What doesn't fit is refused and never cut, and the error says why without having the text in it.
func (s *Settings) SetPrompt(text string) error {
	text = tidy(text)
	if !utf8.ValidString(text) {
		return errors.New("it isn’t text in UTF-8")
	}
	if n := utf8.RuneCountInString(text); n > protocol.MaxPrompt {
		return fmt.Errorf("it has %s characters, and %s is the most", thousands(n), thousands(protocol.MaxPrompt))
	}
	for i, line := range strings.Split(text, "\n") {
		for _, r := range line {
			if unicode.IsControl(r) && r != '\t' {
				return fmt.Errorf("line %d has a control character in it (U+%04X)", i+1, r)
			}
		}
	}
	if err := protocol.CheckPrompt(text); err != nil {
		return err
	}
	s.Prompt = text
	return nil
}

func thousands(n int) string {
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%s,%03d", thousands(n/1000), n%1000)
}
