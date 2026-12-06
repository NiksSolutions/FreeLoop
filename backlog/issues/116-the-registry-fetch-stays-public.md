---
title: The MCP registry fetch follows no redirect to a private address (1.0.2)
status: done
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
Browsing the MCP registry follows no redirect to a loopback or private address, unless the configured registry is itself local.

## Acceptance
- A registry answering with a redirect to `127.0.0.1` or a LAN address is refused.
- A registry configured on a local address still works.

## Notes
- `internal/engine/mcpregistry.go` uses the default client; `publicClient()` is what the other fetches use (SECURITY.md row 16).

## Done, 2026-12-06
- The registry is fetched with the OAuth sign-in's client, made general as `serverClient` in `internal/engine/mcpoauth.go` (`oauthClient` is now that over `http.DefaultTransport`). A redirect to a private or loopback address is refused when it is asked for, by its address or what its name resolves to, and a direct connection once more by the address dialled, so a name that resolves to a public address for the check and to a private one when it is dialled (DNS rebinding) gets no further than the TCP connection, which is closed before any request is sent. Through a proxy only the name is checked: the proxy resolves it. A redirect from https to http is refused too, as the registry's own address must be https unless it is on this computer.
- Decided here, narrower than the PRD's "keeps redirects": a registry that is itself local (a loopback or private address, or a name resolving to one) keeps its redirects to itself and to public addresses, not to another service on this computer or its network, as the OAuth exception was narrowed to the server's own host in the security review of 2026-11-02. Its own host is compared as written, so a registry set as `http://localhost:8080` that redirects to `http://127.0.0.1:8080` is refused.
- Tests: `TestRegistryRedirectsStayPublic` (a registry on the internet, as far as the client can tell, redirecting to loopback, IPv4-mapped loopback, 10/8, 172.16/12, 192.168/16, 169.254/16, 100.64/10, fd00::/8, fe80::/10, NAT64, a rebound name, and https to http, all refused; a redirect to another public address followed) and `TestALocalRegistryKeepsItsOwnRedirects`. Both failed before the fix, with the private service reached.
