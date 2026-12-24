//go:build linux

package main

import "testing"

func TestIsDark(t *testing.T) {
	for _, one := range []struct {
		says  uint32
		theme string
		own   bool
		want  bool
	}{
		{noPreference, "Mint-Y", false, false}, {noPreference, "Mint-Y-Dark", false, true}, {noPreference, "Adwaita", true, true},
		{preferDark, "Mint-Y", false, true}, {preferLight, "Mint-Y-Dark", true, false},
	} {
		if got := isDark(one.says, one.theme, one.own); got != one.want {
			t.Errorf("%+v", one)
		}
	}
}
