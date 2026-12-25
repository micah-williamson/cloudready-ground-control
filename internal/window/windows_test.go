//go:build windows

package window

import "errors"

func skipReal(err error) bool { return errors.Is(err, errNoWebView) }

var isVisible = user.NewProc("IsWindowVisible")

func (s *shell) seen() bool { return s.is(isVisible) && !s.is(isMinimized) }

func (s *shell) minimize() { showWindow.Call(uintptr(s.window), 6) }

func (s *shell) maximize() { showWindow.Call(uintptr(s.window), 3) }
