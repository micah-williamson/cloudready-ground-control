package ask

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

type screen struct {
	io.Reader
	strings.Builder
}

func (*screen) Close() error { return nil }

func typed(text string) (Terminal, *screen) {
	s := &screen{Reader: strings.NewReader(text)}
	return Terminal{Open: func() (io.ReadWriteCloser, error) { return s, nil }}, s
}

func TestTerminal(t *testing.T) {
	q := Question{Title: "Connect this computer?", Text: "The account sam@example.com", Yes: "Connect", No: "Cancel"}
	for text, want := range map[string]Answer{
		"connect\n": Yes, "YES\n": Yes, "Cancel\n": No, "n\n": No, "": None, "\n\n": None, "maybe\ny\n": Yes, "sure\n": None,
	} {
		terminal, s := typed(text)
		if got, err := terminal.Ask(context.Background(), q); got != want || err != nil {
			t.Errorf("%q: %v, %v", text, got, err)
		}
		if !strings.Contains(s.String(), q.Title) || !strings.Contains(s.String(), q.Text) {
			t.Errorf("shown: %s", s.String())
		}
	}
	q.Other, q.No = "Only for me", "Don’t connect"
	for text, want := range map[string]Answer{"only for me\n": Other, "don't connect\n": No, "Don’t connect\n": No, "Connect\n": Yes, "other\n": None} {
		terminal, s := typed(text)
		if got, err := terminal.Ask(context.Background(), q); got != want || err != nil {
			t.Errorf("%q: %v, %v", text, got, err)
		}
		if !strings.Contains(s.String(), `Type "Connect", "Only for me" or "Don't connect": `) {
			t.Errorf("shown: %s", s.String())
		}
	}
	for text, want := range map[string]int{"2\n": 1, "0\n3\nx\n1\n": 0, "": -1} {
		terminal, _ := typed(text)
		if got, err := terminal.Choose(context.Background(), "Which?", []string{"a", "b"}); got != want || err != nil {
			t.Errorf("%q: %v, %v", text, got, err)
		}
	}
}

func TestNobodyAnswers(t *testing.T) {
	in, _ := io.Pipe()
	terminal := Terminal{Open: func() (io.ReadWriteCloser, error) { return &screen{Reader: in}, nil }}
	ctx, done := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer done()
	if got, err := terminal.Ask(ctx, Question{}); got != None || err != nil {
		t.Errorf("%v, %v", got, err)
	}
	none := Terminal{Open: func() (io.ReadWriteCloser, error) { return nil, errors.New("no terminal") }}
	if got, err := (Either{Nobody{}, none}).Ask(ctx, Question{}); got != None || !errors.Is(err, ErrNobody) {
		t.Errorf("%v, %v", got, err)
	}
}
