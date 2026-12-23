package login_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/oknormal/cloudready-ground-control/internal/login"
	"github.com/oknormal/cloudready-ground-control/internal/protocol"
	"github.com/oknormal/cloudready-ground-control/internal/settings"
)

// CloudReady has the login already, and its answer isn't here yet.
func TestCancelBeforeTheAnswer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	asked, taken := make(chan string, 1), make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		switch r.Method {
		case http.MethodPost:
			asked <- r.Header.Get("Authorization")
			cancel()
			<-r.Context().Done()
		case http.MethodDelete:
			taken <- r.Header.Get("Authorization")
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	store := settings.Store{Folder: t.TempDir()}
	if _, err := store.Change(func(s *settings.Settings) error { s.Server = server.URL; return nil }); err != nil {
		t.Fatal(err)
	}
	_, _, err := login.Login{Store: store, Version: "1.0.0", Computer: "desk", System: protocol.Linux, Every: time.Millisecond}.In(ctx, func(string, string) {
		t.Error("there is no code to show")
	})
	if err == nil {
		t.Error("logged in")
	}
	<-asked
	select {
	case got := <-taken:
		if got == "" {
			t.Error("CloudReady can't know which one is taken back")
		}
	default:
		t.Error("someone can still say yes")
	}
}
