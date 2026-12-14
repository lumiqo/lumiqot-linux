# Optional authenticated browser access to managed Gitea

Browser access is opt-in. It is not part of the default installation. `lumiqot gitea web` sets up access to the Worker's managed Gitea through a Gateway session domain and Gateway OIDC. Before you enable it, get authorization for the hostname and for brief service downtime. The managed loopback API, Git and LFS endpoints (`http://127.0.0.1:3031` by default) are unchanged.

## Prerequisites

- Gateway runs in trusted reverse proxy mode with `route_host` set (see the installed Gateway documentation `docs/trusted-reverse-proxy.md`). The Gitea hostname must differ from `route_host`.
- DNS and the edge (for example a Cloudflare tunnel or reverse proxy) forward the dedicated Gitea hostname over HTTPS to the Gateway listener, preserving Host. The command cannot configure DNS or the edge.
- The Gitea container can reach the Gateway issuer over HTTPS with a trusted certificate. Gitea fetches Discovery when the OAuth2 source is saved and when Gitea starts.
- Worker `gitea-status` reports `ready`. The gateway service is enabled.
- Do not run the command through a connection that depends on Gateway. Run it from an independent shell, because Gateway and Worker are restarted.

## Enable

```sh
lumiqot gitea web enable --host gitea.example.com
```

The command takes the update lock. It drains and stops Worker, then stops Gateway. While Gateway is stopped, it does the following:

1. Runs `proxy-origin add` for `https://HOST`.
2. Registers the full-host session domain with the Gitea loopback upstream.
3. Enables OIDC at `https://<route_host>/oidc` if OIDC was never configured. If OIDC was disabled explicitly, the command stops without changes.
4. Registers (or rotates the secret of) the pre-approved `gitea` client with the Gitea compatibility profile and the callback `https://HOST/user/oauth2/lumiqot/callback`.

It then starts Gateway and makes these changes in the managed Gitea `app.ini`:

- `[server] ROOT_URL = https://HOST/`
- `[server] PUBLIC_URL_DETECTION = auto`
- `[oauth2_client] ENABLE_AUTO_REGISTRATION = true`, `ACCOUNT_LINKING = auto`, `USERNAME = userid` and `UPDATE_AVATAR = false`

Next it creates or updates the `lumiqot` OAuth2 source with the scopes `openid profile email`. The client secret goes to Gitea through standard input only. Finally it restarts the Gitea container, waits for `/api/healthz` and converges Worker. The command can be repeated.

Gateway's only identity has `sub` `lumiqo` and the fixed email `lumiqo@localhost.invalid`. Gitea therefore links the first OIDC sign-in to the existing `lumiqo` account automatically. No password is needed, and no other account can be registered through the source. On failure, the command restarts Gateway and Worker and reports the error. Run it again after fixing the cause.

## Sign in

```sh
lumiqot gitea web login
```

This command prints a one-time Gateway URL for `/user/login` on the Gitea host. Treat it as a credential and deliver it only to the authorized user. From the Gitea login page, choose the `lumiqot` sign-in button.

To open a specific page, issue a link for its URL instead:

```sh
lumiqot url https://HOST/lumiqo/example/issues/123
```

The link opens `/user/oauth2/lumiqot?redirect_to=PATH` on the Gitea host. The Gateway session created by the link completes the OIDC sign-in without a button, and Gitea keeps `redirect_to`, including any `#` fragment, in a cookie, so the browser lands on the page. This requires a Gateway version that does not reject queries on Gitea's OAuth2 start route. The same command works for other Gateway session hosts and paths, such as `https://<route_host>/viewer/`. For those hosts, the fragment is dropped.

Internal clients receive loopback URLs such as `http://127.0.0.1:PORT/lumiqo/example/issues/123` from Gitea in `auto` mode. `lumiqot url` accepts such a URL when `PORT` matches the managed Gitea, and maps it to the Gitea web host. Other loopback ports are rejected.

## Verify

- Unauthenticated access to the Gitea host is denied by Gateway, and Gitea has no direct public listener.
- The first sign-in lands as `lumiqo`. A fresh browser session signs in again.
- Internal PAT API, clone/fetch/push and LFS still use loopback HTTP. Check the LFS batch action `href` values on a disposable repository.
- Worker, Viewer and Workflow operations still work, and `gitea-status` `url` remains loopback.

Gitea 28.4.0 generates many URLs from the request Host and scheme in `auto` mode. Some API URLs, including pagination `Link` headers, are based on `ROOT_URL`. Recheck internal clients after upgrades.

## Disable and rebuilds

```sh
lumiqot gitea web disable
```

This command removes the Gateway client, domain and proxy origin, deletes the `lumiqot` source, restores `ROOT_URL` to the loopback URL, removes the added `app.ini` keys and restarts the services. Gateway OIDC itself stays enabled. External login links remain in the Gitea database and are harmless without the source.

Normal Worker setup and container recreation keep `app.ini`. If the Gitea data is rebuilt from scratch, run `enable` again.
