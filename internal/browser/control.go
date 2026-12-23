package browser

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"
)

// pages opens and changes pages over the DevTools of a browser, on two pipes that only Ground Control has. What the browser says is never trusted: it
// only says which pages there are, so the worst that it can do is to have the wrong one loaded again.
type pages struct {
	in      io.WriteCloser
	writing sync.Mutex

	mu      sync.Mutex
	number  int
	waiting map[int]chan answer
	there   []page // in the order in which they came
	had     bool   // there was one
	empty   chan struct{}
	over    chan struct{}
}

type page struct {
	ID   string `json:"targetId"`
	Type string `json:"type"`
	URL  string `json:"url"`
}

type answer struct {
	ID     int            `json:"id"`
	Method string         `json:"method"`
	Result jsontext.Value `json:"result"`
	Error  struct {
		Message string `json:"message"`
	} `json:"error"`
	Params jsontext.Value `json:"params"`
}

const (
	largest = 16 << 20 // bytes of one message
	patient = 15 * time.Second
)

func newPages(in io.WriteCloser, out io.Reader) *pages {
	p := &pages{in: in, waiting: map[int]chan answer{}, empty: make(chan struct{}), over: make(chan struct{})}
	go func() {
		defer close(p.over)
		p.read(out)
	}()
	return p
}

func (p *pages) read(from io.Reader) {
	r := bufio.NewReaderSize(from, 1<<16)
	for {
		var data []byte
		for {
			part, err := r.ReadSlice(0)
			data = append(data, part...)
			if err == nil {
				break
			}
			if !errors.Is(err, bufio.ErrBufferFull) || len(data) > largest {
				return
			}
		}
		var a answer
		if json.Unmarshal(data[:len(data)-1], &a, jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true)) != nil {
			continue
		}
		p.mu.Lock()
		if c := p.waiting[a.ID]; a.ID != 0 && c != nil {
			delete(p.waiting, a.ID)
			c <- a
		} else if a.Method != "" {
			p.happened(a)
		}
		p.mu.Unlock()
	}
}

func (p *pages) happened(a answer) {
	var about struct {
		Info page   `json:"targetInfo"`
		ID   string `json:"targetId"`
	}
	if json.Unmarshal(a.Params, &about, jsontext.AllowInvalidUTF8(true)) != nil {
		return
	}
	at := func(id string) int { return slices.IndexFunc(p.there, func(one page) bool { return one.ID == id }) }
	switch a.Method {
	case "Target.targetCreated":
		if about.Info.Type == "page" && at(about.Info.ID) < 0 {
			p.there, p.had = append(p.there, about.Info), true
		}
	case "Target.targetInfoChanged":
		if i := at(about.Info.ID); i >= 0 {
			p.there[i] = about.Info
		}
	case "Target.targetDestroyed":
		if i := at(about.ID); i >= 0 {
			p.there = slices.Delete(p.there, i, i+1)
		}
		if p.had && len(p.there) == 0 {
			p.had = false
			select {
			case <-p.empty:
			default:
				close(p.empty)
			}
		}
	}
}

func (p *pages) call(session, method string, with map[string]any, into any) error {
	came := make(chan answer, 1)
	p.mu.Lock()
	p.number++
	id := p.number
	p.waiting[id] = came
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.waiting, id)
	}()
	message := map[string]any{"id": id, "method": method, "params": with}
	if session != "" {
		message["sessionId"] = session
	}
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	p.writing.Lock()
	if f, ok := p.in.(*os.File); ok {
		f.SetWriteDeadline(time.Now().Add(patient))
	}
	_, err = p.in.Write(append(data, 0))
	p.writing.Unlock()
	if err != nil {
		return err
	}
	select {
	case a := <-came:
		if a.Error.Message != "" {
			return fmt.Errorf("the browser refused %s: %.200q", method, a.Error.Message)
		}
		if into == nil {
			return nil
		}
		return json.Unmarshal(a.Result, into, jsontext.AllowInvalidUTF8(true))
	case <-p.over:
		return errors.New("the browser ended")
	case <-time.After(patient):
		return fmt.Errorf("the browser doesn't answer %s", method)
	}
}

func address(port int) string { return fmt.Sprintf("http://localhost:%d/", port) }

// open makes the window. With "background", the browser doesn't ask for the keyboard.
func (p *pages) open(port int) error {
	if err := p.call("", "Target.setDiscoverTargets", map[string]any{"discover": true}, nil); err != nil {
		return err
	}
	return p.call("", "Target.createTarget", map[string]any{"url": address(port), "newWindow": true, "background": true}, nil)
}

func (p *pages) visit(port int) error {
	p.mu.Lock()
	there := slices.Clone(p.there)
	p.mu.Unlock()
	if len(there) == 0 {
		return errors.New("there is no page")
	}
	i := slices.IndexFunc(there, func(one page) bool {
		u, err := url.Parse(one.URL)
		return err == nil && here(u.Hostname()) && u.Port() == strconv.Itoa(port)
	})
	method, with := "Page.reload", map[string]any{}
	if i < 0 {
		i, method, with = 0, "Page.navigate", map[string]any{"url": address(port)}
	}
	var attached struct {
		Session string `json:"sessionId"`
	}
	if err := p.call("", "Target.attachToTarget", map[string]any{"targetId": there[i].ID, "flatten": true}, &attached); err != nil {
		return err
	}
	defer p.call("", "Target.detachFromTarget", map[string]any{"sessionId": attached.Session}, nil)
	return p.call(attached.Session, method, with, nil)
}

func (p *pages) front() error {
	p.mu.Lock()
	there := slices.Clone(p.there)
	p.mu.Unlock()
	if len(there) == 0 {
		return errors.New("there is no page")
	}
	return p.call("", "Target.activateTarget", map[string]any{"targetId": there[0].ID}, nil)
}
