# sandbox

Runs an agent and its commands with access to the folders of one product.

| | Linux | macOS | Windows |
| --- | --- | --- | --- |
| Implementation | bubblewrap, pasta | Seatbelt | Process security environments |
| Sandboxed | The agent and its commands | Its commands | The agent and its commands |
| Other local servers | Blocked | Reachable | Blocked |

## Usage

- Call `sandbox.Hook()` first in `main`, and build with `CGO_ENABLED=0` on Linux.
- Create a box with `New`, get the command with `Agent`, and call `Start`, `Wait` and `Close`.
- `Start` verifies the sandbox and returns an error if it doesn't hold.
- `Box.Prefix()` is the shell prefix that runs a command inside the sandbox. It isn't needed on Windows.
- `Config.Open` makes paths and variables available to all commands. `Config.Once` makes them available to one approved command.
- `GROUND_CONTROL_PORTS` contains the ports for servers that the person should see. `Box.Dial` connects to them, and [browser](../browser/README.md) shows them in a window.
- On Linux and Windows, these ports are only open on the computer with `Allow`. On Windows they are at `127.0.0.2`, see `Limits.Address`, and without `Allow` there are none.

## Network

| Mode | Commands | Agent |
| --- | --- | --- |
| `Allow` | Internet | Internet |
| `Listed` | Allowed websites, through a filter | Allowed websites and its own services |
| `Never` | Localhost only | Internet, or only its own services with `Own` |

On Linux, `Listed` uses a network namespace with only localhost. The filter listens on a Unix socket that is mounted into the sandbox. See [filter](../filter/README.md).

## Windows

Requires:

- Windows 11, version 24H2 or later, with the updates of October 2026 or later. No administrator rights are needed. On other versions, including Windows Server 2025, `New` returns `ErrNone`.
- PowerShell 7, or Git for Windows 2.98 or later. Earlier versions of Git Bash don't start in this sandbox. Windows PowerShell 5 starts without its commands.

The agent and its commands are in two separate environments. The agent finds this program in place of `bash`, `git`, `pwsh`, `powershell` and `cmd`, and it passes each command to the environment of the commands. The original shells are blocked for the agent. [psec](psec) calls the Windows functions that [MXC](https://github.com/microsoft/mxc) is built on. MXC itself and its telemetry aren't used.

## Limitations

- Code in the project folder isn't sandboxed when it is run outside of the agent. This includes Git, which can run programs configured in a repository. A command can create such a repository inside the project folder.
- `/etc`, `/usr` and `/opt` are readable. On Windows, so are `C:\Windows`, the names of installed programs, and the programs in `PATH`.
- `.git/config` is read-only, so `git config` and `git push -u` fail. The same goes for the settings of submodules and of worktrees outside of the project folder.
- With `Allow`, other devices on the local network are reachable, except on Windows.
- On Linux, local addresses are blocked as they were when the agent started. With `Allow`, addresses that the computer gets later, such as from a VPN, and its link-local IPv6 addresses are reachable.
- On macOS, the agent process isn't sandboxed, and other local servers are reachable.
- On macOS, a server that listens on all addresses (`0.0.0.0`) is reachable from the local network, also with `Never`. Seatbelt can't distinguish it from `127.0.0.1`. Bind servers to `127.0.0.1`.
- Files that run code later, such as `.mcp.json`, are read-only. If one doesn't exist at the start, commands can create it on Linux, and `Box.Appeared` lists it. On macOS they can't.
- On Windows, the folders of the project can't be renamed or deleted while an agent runs.
- On Windows, Git Bash up to 2.98.0-rc1 crashes in about 1 of 100 starts in the sandbox, before it runs anything. This is a [bug in its runtime](https://github.com/git-for-windows/msys2-runtime/pull/155), fixed for later versions. Ground Control starts the shell of a command again when this happens. It can't do this for a `sh` that another program starts, such as Git for an alias or a hook.
- On Windows, programs that connect to a blocked local server wait until they time out.
- On Windows, no server of the computer can be opened to the agent: `New` returns an error for `Config.Local`. A filter can lead the agent to one, see `Config.Own`.

## Ubuntu

Ubuntu restricts sandboxes with AppArmor. `Problems` detects this and returns the command that installs a profile for the path of the running program. Don't turn off the restriction for the whole system instead: that isn't sufficient on versions with a profile for bubblewrap.

The profile of the `passt` package only lets pasta start programs in `/usr/bin` and `/bin`, so pasta starts Ground Control through `bash`.

With the installed profile, the pasta that Ground Control starts runs under a profile that allows everything, instead of the one of the `passt` package. Otherwise Ground Control couldn't end it. pasta still restricts itself.

## Tests

```sh
go test ./internal/sandbox
```

The Linux tests require bubblewrap and pasta, the Windows tests a supported version, and are skipped otherwise. `main_test.go` lists the environment variables.
