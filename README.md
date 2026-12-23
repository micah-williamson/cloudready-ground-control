# CloudReady Ground Control

Ground Control runs on your computer and starts a coding agent for each new chat in [CloudReady](https://cloudready.dev). You open a chat in the browser, and an agent is there. No terminal needed.

![The Ground Control menu on Linux Mint](docs/menu-linux-mint.png)

## Features

- **One agent per chat.** Chats run side by side and don't wait for each other.
- **Your permissions.** You decide what agents may do, such as pushing branches or deploying. The settings are stored on your computer, and CloudReady can't change them.
- **Sandboxed.** Agents work in the folders of their project, without access to your other files and logins.
- **Guarded browser.** Agents show you their work in a browser window that is separate from yours. On Linux.
- **In your taskbar.** See which agents are running, open their chats, change permissions or stop them.
- **Linux, macOS and Windows.**

Ground Control starts [Claude Code](https://claude.com/claude-code). Support for other agents is planned.

## Requirements

- A CloudReady account
- Claude Code 2.1.356 or later, installed and logged in
- On Linux: `bubblewrap`, `passt` and the kernel module `fuse`, which most distributions load by themselves. See the [packages for your distribution](docs/building.md#packages-for-the-sandbox)
- On Ubuntu 24.04 and later: an AppArmor profile for Ground Control. `ground-control status` shows the command that installs it, which needs `sudo` once
- On Windows, for the sandbox: Windows 11 24H2 or later with current updates, and PowerShell 7 or Git for Windows 2.98 or later. See [The sandbox on Windows](docs/building.md#the-sandbox-on-windows)
- On GNOME, for the icon: the extension [AppIndicator and KStatusNotifierItem Support](https://extensions.gnome.org/extension/615/appindicator-support/)
- For the guarded browser: Chrome, Chromium, Edge or Brave, not installed from Snap or Flatpak, and `xauth` on X11
- Optional: the [GitHub CLI](https://cli.github.com) to create pull requests

`ground-control status` shows what is missing for the sandbox and the guarded browser.

## Install

[Installing Ground Control](docs/installing.md) has the steps for each system, with how to check a download. The files for macOS are signed and notarized by Apple. The files for Windows aren't signed.

Ground Control is tested automatically on Linux, macOS and Windows. On macOS, these tests don't cover Claude Code in the sandbox. Only Linux is also tested by hand, so reports and pull requests for macOS and Windows are welcome.

## How it works

1. Ground Control opens an outgoing connection to CloudReady. It doesn't open any ports.
2. When you start a chat, CloudReady asks Ground Control for an agent.
3. Ground Control checks your settings and starts the agent in your project's folder.
4. The agent connects to the chat.

CloudReady can only send a small, fixed set of messages. None of them can contain a command, a path or a setting, and anything unknown is rejected. The [protocol](PROTOCOL.md) describes every message.

## Permissions

Each permission is set to **Allow**, **Ask** or **Never**. New chats can be set to Allow or Ask.

| Permission | Default |
| --- | --- |
| Start an agent for a new chat | Allow |
| Read and edit files in the project folder | Allow |
| Run commands | Allow |
| Create branches and commits | Allow |
| Push branches and create pull requests | Allow |
| Push to main or master, and merge | Ask |
| Deploy | Ask |

- **Ask** shows the exact command in the chat. An answer counts once.
- **Pushes** are made by Ground Control, so agents don't get your Git login. Agents can push branches, but not tags, and can't delete remote branches. Ground Control pushes from a copy of the repository, which needs additional disk space if the settings folder is on another drive.
- **Deploying** requires a login that you open for each product with `ground-control logins --add <path>`. With Ask, only the approved command can read it. With Allow, every command of the agent can.
- **Claude Code settings**, hooks and plugins of your own aren't used. `CLAUDE.md` and `AGENTS.md` in the project are.

## Sandbox

The sandbox is on by default.

| Setting | Options | Default |
| --- | --- | --- |
| Agent's internet | Allow, Only these websites, Never | Allow |
| Browser, localhost | Never, Restricted ports, Allow all | Restricted ports |
| Browser, public internet | Never, Ask, Allow | Ask |

It uses [bubblewrap](https://github.com/containers/bubblewrap) and [pasta](https://passt.top) on Linux, Seatbelt on macOS, and the process sandbox of Windows 11. Older versions of Windows and Windows Server have no sandbox, and agents run without one there.

### Guarded browser

An agent can show you a page of a server that it started. Ground Control opens it in a browser window with an empty profile and a sandbox of its own. The two browser settings above decide what the page can reach. An agent can't change them, and can only choose which of its ports to show.

- The window opens by itself. After you close it, it stays closed until you write in the chat again or choose "Open page" in the menu.
- **Restricted ports** are those of the servers that the agent started. By default, the page can't reach other local servers or your other programs.
- With **Ask**, the page can only reach a website on the internet after you allow it.
- The profile is deleted when the window closes.

The guarded browser is available on Linux. The version for macOS is experimental and never reaches the public internet.

### Websites

With "Only these websites", everything that isn't on your list is refused. Add websites with `ground-control websites --add <name>`, or from "Refused websites" in the menu.

## Security

- An agent acts on the messages in its chat. Anyone with access to your CloudReady account can instruct it, within the permissions you set.
- A sandbox reduces risk but doesn't eliminate it. Without one, permissions can be bypassed by a script.
- Pushes and deployments are recognized by their commands. A script can deploy if its keys are in the project folder.
- Code written by an agent runs with your full access when you run it yourself. This includes Git commands in a repository that an agent created inside the project folder.
- With the internet set to Allow, an agent can send out anything in the project folder. Keep production secrets out of it, or use "Only these websites".
- What you type into a page of an agent reaches the agent, also in the guarded browser. In your own browser, such a page can send data to the internet.
- On macOS, devices in your local network can reach a server of an agent that listens on all addresses (`0.0.0.0`), whatever the internet is set to.
- Use a login for deploying that has no other rights.
- Protect your main branch in your Git host, in addition to the permission here.

## Commands

| Command | Description |
| --- | --- |
| `ground-control install` | Connect this computer to CloudReady |
| `ground-control add` | Use the current folder for another product |
| `ground-control status` | Show the connection and running agents, and whether github.com has a newer version |
| `ground-control permissions` | Show or change permissions |
| `ground-control websites` | Show or change the list of allowed websites |
| `ground-control logins` | Show or change the logins that agents can use to deploy |
| `ground-control start`, `stop` | Start or stop Ground Control |
| `ground-control login`, `logout` | Log in or out of CloudReady. Folders and permissions are kept |
| `ground-control uninstall` | Disconnect, and remove settings and autostart |

Run `ground-control help` for all commands and options.

## Files

| System | Settings folder |
| --- | --- |
| Linux | `~/.config/ground-control` |
| macOS | `~/Library/Application Support/ground-control` |
| Windows | `%LocalAppData%\ground-control` |

The folder contains the settings, the credential for CloudReady and a local log. Only your user account can read the credential. On Windows it is also encrypted.

## Building from source

```sh
CGO_ENABLED=0 go build -trimpath ./cmd/ground-control
```

See [Building Ground Control](docs/building.md) for macOS, Windows, tests and reproducible builds, and [Releasing](docs/releasing.md) for how releases are made.

## License

[MIT](LICENSE). `internal/systray` is a modified copy of [fyne.io/systray](https://github.com/fyne-io/systray), licensed under [Apache 2.0](internal/systray/LICENSE).
