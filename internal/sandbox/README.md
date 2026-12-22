# sandbox

Runs an agent and its commands with access to the folders of one product.

| | Linux | macOS | Windows |
| --- | --- | --- | --- |
| Implementation | bubblewrap, pasta | Seatbelt | Not available |
| Sandboxed | The agent and its commands | Its commands | |
| Other local servers | Blocked | Reachable | |

## Usage

- Call `sandbox.Hook()` first in `main`, and build with `CGO_ENABLED=0` on Linux.
- Create a box with `New`, get the command with `Agent`, and call `Start`, `Wait` and `Close`.
- `Start` verifies the sandbox and returns an error if it doesn't hold.
- `Box.Prefix()` is the shell prefix that runs a command inside the sandbox.
- `Config.Open` makes paths and variables available to all commands. `Config.Once` makes them available to one approved command.
- `GROUND_CONTROL_PORTS` contains the ports that are reachable from the computer.

## Network

| Mode | Commands | Agent |
| --- | --- | --- |
| `Allow` | Internet | Internet |
| `Listed` | Allowed websites, through a filter | Allowed websites and its own services |
| `Never` | Localhost only | Internet, or only its own services with `Own` |

On Linux, `Listed` uses a network namespace with only localhost. The filter listens on a Unix socket that is mounted into the sandbox. See [filter](../filter/README.md).

## Limitations

- Code in the project folder isn't sandboxed when it is run outside of the agent. This includes Git, which can run programs configured in a repository.
- `/etc`, `/usr` and `/opt` are readable.
- `.git/config` is read-only, so `git config` and `git push -u` fail.
- With `Allow`, other devices on the local network are reachable.
- Local addresses are blocked as they were when the agent started.
- On macOS, the agent process isn't sandboxed, and other local servers are reachable.

## Tests

```sh
go test ./internal/sandbox
```

The Linux tests require bubblewrap and pasta, and are skipped otherwise. `main_test.go` lists the environment variables.
