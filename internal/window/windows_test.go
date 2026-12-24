//go:build windows

package window

import "errors"

func skipReal(err error) bool { return errors.Is(err, errNoWebView) }
