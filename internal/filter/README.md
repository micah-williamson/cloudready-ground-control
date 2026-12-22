# filter

An HTTP and HTTPS proxy that only connects to allowed websites. It is the only way out of the sandbox when the internet is set to "Only these websites".

## Checks

- **Host name:** must be on the list. IP addresses and ports other than 80 and 443 are rejected.
- **TLS server name:** must match the requested host. Unencrypted requests are checked one by one.
- **Address:** must be public. Connections to the computer and its local network are rejected.

Encrypted traffic isn't decrypted, and no certificate is installed.

## Limitations

- Allowed websites that accept uploads, such as GitHub, can receive data.
- Websites that share a provider with an allowed one may be reachable through domain fronting.
- Paths and content aren't checked.

## Compatibility

Programs need to support `HTTPS_PROXY`. curl, wget, Git over HTTPS, npm, pip, uv, Python, Go, Node.js 22.21 or later, and Chromium work with the default list.

Not supported: Git over SSH, HTTP/3, database protocols, DNS lookups, and programs that ignore proxy settings, such as Java by default.
