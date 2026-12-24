# browser

Shows a page of an agent to the person, in a browser window with a sandbox of its own. The agent can only give the number of one of its ports.

It uses an installed Google Chrome, Chromium, Microsoft Edge or Brave with an empty profile. The person's own browser and profile aren't touched.

| | Linux | macOS | Windows |
| --- | --- | --- | --- |
| Implementation | bubblewrap | Seatbelt | Not available |
| Network of the window | None. A gate on a Unix socket is the only way out | One port of localhost, where the gate is | |
| Sandbox of the browser for its pages | On | Off, because it can't run inside of Seatbelt | |
| Public internet | Never, Ask or Allow | Never | |
| Page can be opened in another browser | Only with the agent's internet set to Allow | Yes | |

The macOS implementation is experimental.

## The gate

The gate runs outside of the sandbox and decides about each connection.

- **Localhost:** the ports of the agent, all ports, or none, as set with `browser-localhost`. Ports of other agents are refused.
- **Websites:** none, those that the person allows in the chat, or all, as set with `browser-internet`. An answer counts until the window closes. After five refusals, no more questions are asked. The checks are those of [filter](../filter/README.md).

**Links to other programs**, such as `mailto`, `tel`, `ssh` and unknown ones, are closed. Only `http` and `https` pages open. On Linux the programs of the computer aren't in the sandbox, and neither is the session bus.

Fetches, forms, links, redirects, popups, WebSocket, WebRTC, DNS prefetching, downloads and service workers all end there or have no network.

## The window

- One window per agent. Showing a page again loads it again, at most every five seconds.
- It opens without taking the keyboard.
- After it was closed, an agent can open it again only when the person has written in the chat. "Page" in the window of Outpost, or "Open page" in its menu, always opens it.
- It closes with its agent. The profile is deleted when it closes. On Linux it is only kept in memory.
- Its frame is blue, so that it can be told apart. Edge and Brave may ignore that.

## The screen on Linux

- **X11:** the window connects through a relay as an untrusted client, so it can't see other windows or type into them. This needs `xauth` and the X11 SECURITY extension. Without them, no window opens.
- **Wayland:** a relay only passes on the interfaces that a window needs. Screenshots, virtual keyboards, clipboard managers and activation aren't among them.

## Ubuntu

Ubuntu restricts sandboxes with AppArmor. The profile that [sandbox](../sandbox/README.md) suggests also covers the window and the sandbox of the browser in it. Without the profile, no window opens. The browser is never started without its own sandbox on Linux.

The package `chromium` of Ubuntu is the Snap version, so Google Chrome is needed there. `outpost status` lists what the window lacks, with the commands to install it.

## Limitations

- What the person types into the page reaches the agent, because it is the agent's page.
- With "Ask" or "Allow", allowed websites can receive data.
- Browsers from Snap or Flatpak aren't supported.
- There is no sound, camera, microphone, printing, graphics card or saved download. WebGL runs on the processor.
- On X11, text can be pasted into the window but not copied out of it.
- A page that breaks out of the browser stays in the sandbox of the window, but can read the clipboard.
- On Wayland, "Open page" can't always bring an open window to the front.

## Tests

```sh
go test ./internal/browser
```

`TestNothingGetsOut` opens a page that tries to send data out in each of these ways, first in a browser without a sandbox and then in the window, and counts what arrives.

All tests that start a browser run in a sandbox of their own, without the network, the session bus, the home folder and the screen of the computer. Stand-ins for `xdg-open`, `gio` and the desktop portal write down what they are asked for. See `internal/fake/world_linux.go`.

The tests with a window require Linux, bubblewrap, xauth, Xvfb, D-Bus and one of the browsers, and are skipped otherwise. On Ubuntu they also need an AppArmor profile for `unshare`, which makes their sandbox. `.github/workflows/test.yml` has one.

| Variable | Description |
| --- | --- |
| `OUTPOST_TEST_TOOLS` | Folder with further programs, such as Xvfb |
| `OUTPOST_TEST_SCREEN` | Variables of another screen to use, such as `WAYLAND_DISPLAY=/tmp/x/wayland-0` |
| `OUTPOST_TEST_REQUIRE=1` | Fail instead of skipping |
