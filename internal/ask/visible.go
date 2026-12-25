package ask

import (
	"fmt"
	"strings"
	"unicode"
)

// Visible writes a text that somebody else made, such as the command of an agent, so that all of it can be seen: what turns the writing direction, what
// takes no room and what looks like a space is written as its number. Each line has a mark before it, so that no line of it looks like one of the question.
func Visible(text string) string {
	var b strings.Builder
	for i, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("> ")
		for _, r := range line {
			if unicode.IsPrint(r) && !blank(r) {
				b.WriteRune(r)
			} else {
				fmt.Fprintf(&b, "[U+%04X]", r)
			}
		}
	}
	return b.String()
}

// blank are the letters that nobody sees.
func blank(r rune) bool {
	return r == 0x115f || r == 0x1160 || r == 0x2800 || r == 0x3164 || r == 0xffa0
}

// What fits in a question of the system. Some cut what is longer, and nobody would see that there is more.
const (
	mostShown = 400
	mostLines = 8
)

// Fits says whether a text can be in a question on the desktop, all of it.
func Fits(text string) bool {
	return len([]rune(text)) <= mostShown && strings.Count(text, "\n") < mostLines
}
