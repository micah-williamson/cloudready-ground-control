package background

import (
	"encoding/xml"
	"strings"
)

// These are the files that systems read to start Outpost. They are here together, so that their tests run everywhere.

// variable is one that the program gets.
type variable struct{ name, value string }

// unit is for systemd. It gives Outpost time to stop its agents by itself. Then nothing that they started stays.
func unit(program string, variables []variable) string {
	quoted := func(s string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "%", "%%").Replace(s) + `"`
	}
	text := `[Unit]
Description=CloudReady Outpost
StartLimitIntervalSec=300
StartLimitBurst=5

[Service]
ExecStart=` + strings.ReplaceAll(quoted(program), "$", "$$") + ` run
Restart=on-failure
RestartSec=5
KillMode=mixed
TimeoutStopSec=30
`
	for _, v := range variables {
		text += "Environment=" + quoted(v.name+"="+v.value) + "\n"
	}
	return text + "\n[Install]\nWantedBy=default.target\n"
}

// entry is for the autostart folder of a desktop, where there is no systemd.
func entry(program string, variables []variable) string {
	return `[Desktop Entry]
Type=Application
Name=CloudReady Outpost
Exec=` + execOf(program, "run", variables) + `
Terminal=false
NoDisplay=true
`
}

// Exec is the line of a desktop entry that runs a command of Outpost, with the variables that it has now.
func Exec(program, command string) string { return execOf(program, command, variables()) }

// execOf quotes everything twice: as an argument, and as a text of the file.
func execOf(program, command string, variables []variable) string {
	quoted := func(s string) string {
		return `"` + Text(strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", "$", `\$`, "%", "%%").Replace(s)) + `"`
	}
	line := "env"
	for _, v := range variables {
		line += " " + quoted(v.name+"="+v.value)
	}
	return line + " " + quoted(program) + " " + command
}

// Text is a text of a desktop entry.
func Text(s string) string { return strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(s) }

// Shell is the line of a script that runs a command of Outpost, with the variables that it has now.
func Shell(program, command string) string {
	quoted := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	line := "exec env"
	for _, v := range variables() {
		line += " " + quoted(v.name+"="+v.value)
	}
	return line + " " + quoted(program) + " " + command
}

func escaped(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// agent is a LaunchAgent. It comes back after a crash, but not after "Quit".
func agent(label, program string, variables []variable) string {
	text := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + escaped(label) + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + escaped(program) + `</string>
		<string>run</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>ExitTimeOut</key>
	<integer>30</integer>
	<key>EnvironmentVariables</key>
	<dict>
`
	for _, v := range variables {
		text += "\t\t<key>" + escaped(v.name) + "</key>\n\t\t<string>" + escaped(v.value) + "</string>\n"
	}
	return text + "\t</dict>\n</dict>\n</plist>\n"
}

// task is a scheduled task, for the person with this id. conhost starts the program without a window. Priority 5 is the usual one: a task gets a
// lower one otherwise, and so would its agents. Windows counts a task as running until its conhost has ended, also a moment after "stop", and would
// ignore a new start then. So the one before is stopped instead. That ends conhost, and not the program.
func task(person, conhost, program string) string {
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>Starts CloudReady Outpost when you log in</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>` + escaped(person) + `</UserId>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>` + escaped(person) + `</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>StopExisting</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>5</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>` + escaped(conhost) + `</Command>
      <Arguments>--headless "` + escaped(program) + `" run</Arguments>
    </Exec>
  </Actions>
</Task>
`
}
