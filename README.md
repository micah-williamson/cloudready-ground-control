# CloudReady Ground Control

Ground Control runs on your computer and starts a coding agent for each new chat in [CloudReady](https://cloudready.dev). You open a chat in the browser, and an agent is there. No terminal needed.

![The Ground Control menu on Linux Mint](docs/menu-linux-mint.png)

> [!NOTE]
> Ground Control is in development and has no release yet. Some of what is described here is not finished.

## Features

- **One agent per chat.** Chats run side by side and don't wait for each other.
- **Your permissions.** You decide what agents may do, such as pushing branches or deploying. The settings are stored on your computer, and CloudReady can't change them.
- **Sandboxed.** Agents work in the folders of their project, without access to your other files and logins.
- **In your taskbar.** See which agents are running, open their chats, change permissions or stop them.
- **Linux, macOS and Windows.**

Ground Control starts [Claude Code](https://claude.com/claude-code). Support for other agents is planned.

## Requirements

- A CloudReady account
- Claude Code 2.1.356 or later, installed and logged in
- On Linux: `bubblewrap` and `passt`. See the [packages for your distribution](docs/building.md#packages-for-the-sandbox)
- On GNOME, for the icon: the extension [AppIndicator and KStatusNotifierItem Support](https://extensions.gnome.org/extension/615/appindicator-support/)
- Optional: the [GitHub CLI](https://cli.github.com) to create pull requests

`ground-control status` shows what is missing.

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
| Push to main or master, and merge | Never |
| Deploy | Never |

- **Ask** shows the exact command in the chat. An answer counts once.
- **Pushes** are made by Ground Control, so agents don't get your Git login. Agents can push branches, but not tags, and can't delete remote branches.
- **Deploying** requires a login that you open for each product with `ground-control logins --add <path>`. With Ask, only the approved command can read it. With Allow, every command of the agent can.
- **Claude Code settings**, hooks and plugins of your own aren't used. `CLAUDE.md` and `AGENTS.md` in the project are.

## Sandbox

The sandbox is on by default.

| Setting | Options | Default |
| --- | --- | --- |
| Agent's internet | Allow, Only these websites, Never | Allow |
| Browser, localhost | Never, Its own ports, All | Its own ports |
| Browser, public internet | Never, Ask, Allow | Never |

It uses [bubblewrap](https://github.com/containers/bubblewrap) and [pasta](https://passt.top) on Linux, and Seatbelt on macOS. A sandbox for Windows is in development.

## Security

- An agent acts on the messages in its chat. Anyone with access to your CloudReady account can instruct it, within the permissions you set.
- A sandbox reduces risk but doesn't eliminate it. Without one, permissions can be bypassed by a script.
- Pushes and deployments are recognized by their commands. A script can deploy if its keys are in the project folder.
- Code written by an agent runs with your full access when you run it yourself.
- With the internet set to Allow, an agent can send out anything in the project folder. Keep production secrets out of it, or use "Only these websites".
- Use a login for deploying that has no other rights.
- Protect your main branch in your Git host, in addition to the permission here.

## Commands

| Command | Description |
| --- | --- |
| `ground-control install` | Connect this computer to CloudReady |
| `ground-control add` | Use the current folder for another product |
| `ground-control status` | Show the connection and running agents |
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

See [Building Ground Control](docs/building.md) for macOS, Windows, tests and reproducible builds.

## License

[MIT](LICENSE). `internal/systray` is a modified copy of [fyne.io/systray](https://github.com/fyne-io/systray), licensed under [Apache 2.0](internal/systray/LICENSE).
