# Publish services through Lumiqot Gateway

Lumiqo Gateway runs as a Linux user service, including on WSL. It handles Bearer-authenticated API and MCP paths, signed GitHub webhook paths, and session-authenticated web services by hostname. Run the CLI as the user who runs the Gateway. Its configuration is stored in `~/.config/lumiqo-gateway/gateway.yaml`.

## Check availability and publication

```sh
lumiqot service status gateway --json
lumiqot status --json
lumiqot gateway route list
lumiqot gateway domain list
```

- Use the service status to check whether the unit is loaded, running, and ready. Gateway is enabled by default and creates a configuration with the bundled routes on start when none exists. Use `lumiqot service disable gateway` to keep it stopped, and `lumiqot service enable gateway` to start it again and enable it on boot.
- In the status snapshot, inspect `components.gateway.value` for the listener, connectivity provider, configured public URL, and any connectivity diagnostic. Compare the saved and active entries in the route and domain outputs. When running, `in_sync` reports whether they agree. The domain output also shows which host serves the path routes.
- For the external path, check the deployment's DNS, TLS, and relay configuration and verify the intended URL from outside the host. In the Lumiqo environment, use the Notion network and connectivity notes. `public_url` records the intended URL. DNS, certificates, and any separately managed ingress are configured independently.
- Use `local` with a separately managed HTTPS reverse proxy, `home-relay` with an existing home relay, or `managed-tunnel` for a Cloudflare named tunnel started by Gateway. Managed tunnel configuration requires a public URL, tunnel ID, and an absolute credentials file path readable by the Gateway service. Use `journalctl --user -u lumiqot-gateway.service` for service diagnostics.

## Publish an API by path and issue an API key

Use `--path` or `--path-prefix` and set `--upstream` to an HTTP origin or an absolute Unix socket. Set `--rewrite` only when the upstream needs a fixed path. Configurations created by `lumiqot gateway init --bundled-routes` already forward `/remote/mcp` to Remote and the `/lumiqot/host` subtree to Host with Bearer authentication.

An API or MCP client needs an API key. Create a Bearer route and issue a key that works across all Bearer routes in the Gateway instance.

```sh
lumiqot gateway route add --path /remote/mcp --auth bearer --upstream "unix/$XDG_RUNTIME_DIR/lumiqot-remote/mcp.sock" --rewrite /mcp
lumiqot gateway api-key issue --name mcp-client
lumiqot gateway api-key list
```

- Clients send `Authorization: Bearer <token>`. Gateway authenticates the request and strips that header before forwarding it. Keep the token out of repositories, logs, and browser-delivered code. The issue command displays it once. The list shows names and UTC creation times.
- Revoke a key across all Bearer routes with `lumiqot gateway api-key delete --name mcp-client`. Key changes take effect immediately on a running Gateway. Remove a route with `lumiqot gateway route remove --path /remote/mcp`.
- Verify the backend locally, then check the public HTTPS endpoint with and without the token. Missing or invalid credentials should return `401`. For MCP, also verify initialization and streaming.

## Publish a GitHub App webhook

To register the bundled GitHub Issue Worker at `/hooks/github`, use the dedicated command. It sets up Worker verification for the selected installation and seven supported events. Gateway serves the fixed route when the user runtime directory is available.

```sh
lumiqot gateway worker-webhook register --secret-file /absolute/private/github-webhook-secret \
  --installation 456
```

Use an absolute path to an owner-only file holding the secret configured in GitHub. For multiple installation IDs, configure Worker’s `github-webhook.json` directly. Migrate any custom GitHub App webhook URL to the fixed path before validating the new Gateway configuration. Worker verifies the signature, event and installation and reconciles against GitHub. Verify with a real delivery for an allowed event. [Worker setup and migration](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/WEBHOOKS.md)

## Forward a hostname with session authentication

Hostname forwarding supports `local` and `home-relay` and sends requests to a numeric loopback HTTP address with a port after checking the browser session. Before registration, configure a dedicated `session_tls` listener and certificate or set up `trusted_reverse_proxy` with HTTPS at the edge. [Gateway session setup](https://github.com/lumiqo/lumiqo-gateway#sign-in-to-a-web-service-with-a-one-time-link)

```sh
lumiqot gateway domain add --host app.example.net \
  --upstream http://127.0.0.1:3000
lumiqot gateway domain list
lumiqot gateway session issue --host app.example.net
```

- The first domain registration sets the host for existing authenticated path routes from the hostname in `public_url`. If the URL is unset, include `--route-host` with the existing path-route hostname or IP. A full-host session domain uses a separate hostname from existing path routes. Existing clients must use the configured path-route host, which remains set after the last forwarded domain is removed.
- Configure DNS and TLS for the new hostname and have the external ingress preserve the original HTTP `Host` header when forwarding to Gateway. Verify the new hostname over HTTPS and recheck the existing authenticated endpoints. Remove the forwarding with `lumiqot gateway domain remove --host app.example.net`. Domain changes apply on a running Gateway or at its next start.
- For direct YAML edits, keep a recoverable copy of the current configuration and referenced secret files. Use `lumiqot gateway` to `validate` the configuration and `reload` live routing changes. Listener and connectivity changes require a restart. If an edit fails, restore the prior configuration and validate it before retrying.

## Browser sessions and PWA sign-in

A Gateway login link grants one sign-in within five minutes. Treat it as a secret. The session and cookie are scoped to the host and last 90 days. With 30 days or less remaining, an authenticated browser request renews both for another 90 days. OIDC token checks do not renew them. An already authorized browser can still follow a used or expired link while Gateway remembers the destination (up to 24 hours after expiry).

For an installed PWA with a valid Push subscription, run the following as the `notify` service user with the same state directory and Gateway CLI access. Confirm the target device before sending a sign-in link.

```sh
lumiqot-notify login --list
lumiqot-notify login --device ID
```

With exactly one subscription, `lumiqot-notify login` selects it automatically. Use `--all` only when every registered device should receive a separate link. Tap the notification before expiry to sign in and open `/pwa/inbox`. The URL stays out of CLI output and the shared Inbox.
