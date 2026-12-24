package ask

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// Terminal asks in the terminal that the command was typed in. It opens the terminal itself and doesn't read the input of the command, so an agent
// or a script that only passes on some text can't answer for the person.
type Terminal struct {
	// Open is another terminal, for tests.
	Open func() (io.ReadWriteCloser, error)
}

func (t Terminal) Ask(ctx context.Context, q Question) (Answer, error) {
	answer := None
	q.Yes, q.No, q.Other = keyed(q.Yes), keyed(q.No), keyed(q.Other)
	prompt := fmt.Sprintf("Type %q or %q: ", q.Yes, q.No)
	if q.Other != "" {
		prompt = fmt.Sprintf("Type %q, %q or %q: ", q.Yes, q.Other, q.No)
	}
	err := t.talk(ctx, fmt.Sprintf("\n%s\n%s\n", q.Title, q.Text), prompt, func(said string) bool {
		said = keyed(said)
		switch {
		case q.Other != "" && strings.EqualFold(said, q.Other):
			answer = Other
		case strings.EqualFold(said, q.Yes), strings.EqualFold(said, "yes"), strings.EqualFold(said, "y"):
			answer = Yes
		case strings.EqualFold(said, q.No), strings.EqualFold(said, "no"), strings.EqualFold(said, "n"):
			answer = No
		}
		return answer != None
	})
	return answer, err
}

// keyed is a text with the apostrophe that keyboards have.
func keyed(text string) string { return strings.ReplaceAll(text, "’", "'") }

// Line lets the person type something, until `understood` takes it. It gives no error when they didn't.
func (t Terminal) Line(ctx context.Context, title, prompt string, understood func(said string) bool) error {
	return t.talk(ctx, "\n"+title+"\n", prompt, understood)
}

// Choose lets the person pick one of several, and gives its index, or -1 without an answer.
func (t Terminal) Choose(ctx context.Context, title string, all []string) (int, error) {
	list := "\n" + title + "\n"
	for i, one := range all {
		list += fmt.Sprintf("  %d  %s\n", i+1, one)
	}
	chosen := -1
	err := t.talk(ctx, list, fmt.Sprintf("Type a number from 1 to %d: ", len(all)), func(said string) bool {
		n, err := strconv.Atoi(said)
		if err != nil || n < 1 || n > len(all) {
			return false
		}
		chosen = n - 1
		return true
	})
	return chosen, err
}

func (t Terminal) talk(ctx context.Context, show, prompt string, understood func(string) bool) error {
	open := t.Open
	if open == nil {
		open = terminal
	}
	screen, err := open()
	if err != nil {
		return ErrNobody
	}
	defer screen.Close()
	fmt.Fprint(screen, show)
	lines, done := make(chan string), make(chan struct{})
	defer close(done)
	go func() {
		defer close(lines)
		for in := bufio.NewScanner(screen); in.Scan(); {
			select {
			case lines <- in.Text():
			case <-done:
				return
			}
		}
	}()
	for {
		fmt.Fprint(screen, prompt)
		select {
		case said, more := <-lines:
			if !more || understood(strings.TrimSpace(said)) {
				return nil
			}
		case <-ctx.Done():
			fmt.Fprintln(screen)
			return nil
		}
	}
}

func terminal() (io.ReadWriteCloser, error) {
	if runtime.GOOS != "windows" {
		return os.OpenFile("/dev/tty", os.O_RDWR, 0)
	}
	in, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		in.Close()
		return nil, err
	}
	return console{in, out}, nil
}

type console struct{ in, out *os.File }

func (c console) Read(b []byte) (int, error)  { return c.in.Read(b) }
func (c console) Write(b []byte) (int, error) { return c.out.Write(b) }
func (c console) Close() error                { c.in.Close(); return c.out.Close() }
