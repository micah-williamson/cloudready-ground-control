package claude

import (
	"context"
	"encoding/json/v2"
	"errors"

	"github.com/oknormal/cloudready-ground-control/internal/protocol"
)

// States asks Claude Code which of its sessions on this computer wait for the person, and for what, by the number of their process. That is
// "claude agents --json". It doesn't have the question whether a folder is trusted, nor the login when Claude Code starts for the first time.
//
// The list also has the names and folders of all sessions. Nothing of that is kept, or in an error.
func States(ctx context.Context) (map[int]protocol.Waits, error) {
	program, err := find()
	if err != nil {
		return nil, err
	}
	said, err := ask(ctx, program, nil, "agents", "--json")
	if err != nil {
		return nil, errors.New("Claude Code doesn't list its sessions")
	}
	return states([]byte(said))
}

func states(said []byte) (map[int]protocol.Waits, error) {
	var all []struct {
		Pid    int    `json:"pid"`
		Status string `json:"status"`
		For    string `json:"waitingFor"`
	}
	if json.Unmarshal(said, &all) != nil {
		return nil, errors.New("Claude Code lists its sessions in another way than expected")
	}
	waiting := map[int]protocol.Waits{}
	for _, one := range all {
		if one.Pid > 0 && one.Status == "waiting" {
			waiting[one.Pid] = waitsFor(one.For)
		}
	}
	return waiting, nil
}

func waitsFor(what string) protocol.Waits {
	switch what {
	case "permission prompt", "sandbox request": // the second one is for a website, from the sandbox of Claude Code
		return protocol.WaitsPermission
	case "input needed":
		return protocol.WaitsInput
	case "dialog open":
		return protocol.WaitsDialog
	}
	return protocol.WaitsOther
}
