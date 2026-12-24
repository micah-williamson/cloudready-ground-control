// Package login logs this computer out of CloudReady, and in again through the browser. The settings say which CloudReady that is, so it has to be set
// up before.
package login

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Login is what it needs to know about this computer.
type Login struct {
	Store    settings.Store
	Version  string
	Computer string
	System   protocol.System
	Every    time.Duration // how often it asks whether the person said yes
}

// ErrUntold says that the credential is deleted here, and may still count in CloudReady.
var ErrUntold = errors.New("CloudReady couldn't be told")

// In waits until the person said yes in the browser. show gets the code, which the page shows too, and the address of the page.
//
// The folders, the logins and the permissions belong to the computer, so they stay, also with another account. Only what was agreed to about agents of
// others is of the account.
func (l Login) In(ctx context.Context, show func(code, address string)) (now settings.Settings, err error) {
	before, err := l.Store.Load()
	if err != nil {
		return before, err
	}
	if err := l.nobody(before); err != nil {
		return before, err
	}
	credential := protocol.NewCredential()
	client := link.NewClient(before.Server, credential, l.Version)
	defer func() {
		if err != nil { // Nothing that CloudReady takes for logged in stays behind. It can have the login also when its answer never came
			client.CancelLogin(ctx)
		}
	}()
	asked, err := client.AskLogin(ctx, l.Computer, l.System)
	if err != nil {
		return before, err
	}
	show(asked.Code, before.Server+"/app/login/"+asked.Login)
	as, err := client.LoggedIn(ctx, time.Duration(asked.Lasts)*time.Millisecond, l.Every)
	if err != nil {
		return before, err
	}
	// Before the credential, so that no connection of the new account ever goes with the name of the one before.
	now, err = l.Store.Change(func(s *settings.Settings) error {
		if s.Server != before.Server { // it was set up anew meanwhile
			return errors.New("the settings changed meanwhile. Log in again")
		}
		if err := l.nobody(*s); err != nil {
			return err
		}
		if s.Account != as.Account {
			for i := range s.Products {
				s.Products[i].Others = protocol.No
			}
		}
		s.Account, s.Runner = as.Account, "" // the next connection says who that is
		return nil
	})
	if err == nil {
		err = l.Store.LogIn(credential)
	}
	return now, err
}

// nobody makes sure that no one is logged in.
func (l Login) nobody(s settings.Settings) error {
	credential, err := l.Store.Credential()
	if err == nil && credential != "" {
		err = fmt.Errorf("this computer is logged in already, as %s", s.Account)
	}
	return err
}

// Out deletes the credential here and then ends it in CloudReady. In between, gone tells Outpost, when it runs, which stops its agents. Without
// a connection it gives ErrUntold. The folder and the permissions stay.
func (l Login) Out(ctx context.Context, gone func()) error {
	credential, unreadable := l.Store.Credential()
	now, broken := l.Store.Load()
	if err := l.Store.LogOut(); err != nil {
		return err
	}
	gone()
	err := errors.Join(unreadable, broken)
	if err == nil && credential != "" {
		err = link.NewClient(now.Server, credential, l.Version).LogOut(ctx)
	}
	if err != nil && (credential != "" || unreadable != nil) {
		return fmt.Errorf("%w: %w", ErrUntold, err)
	}
	return nil
}
