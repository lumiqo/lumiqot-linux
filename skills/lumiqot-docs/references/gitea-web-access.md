# Optional authenticated browser access to managed Gitea

This is an operator/AI setup procedure, not a default installation step. Do not expose Gitea automatically. Obtain authorization for the intended hostname, access policy, configuration changes and service restarts. Keep the managed loopback API, Git and LFS endpoints unchanged. This procedure is based on source investigation of Gitea 28.4.0 and Gateway OIDC compatibility support; production end-to-end validation is still pending. Check installed versions and current source before applying it.

## Discover the environment

- Read [Gateway publication](gateway-publish.md), and the installed Gateway version's OIDC and trusted reverse proxy documentation (source repository: lumiqo-gateway, docs/oidc.md and docs/trusted-reverse-proxy.md).
- Inspect Gateway service status, saved/active domains, connectivity provider, actual configuration and managed Gitea status. Locate the persistent app.ini and container bind mount from the running deployment. Do not print secrets.
- Identify the actual DNS, TLS termination, ingress peer, issuer and dedicated Gitea browser hostname. Do not assume a particular tunnel, reverse proxy or LAN topology. Confirm HTTPS from both browser and Gitea container, including certificate and hostname validation.
- Record baseline internal PAT/API, Git, LFS and Viewer operation. Back up app.ini and Gateway configuration securely; preserve existing auth sources, routes and signing keys. Arrange restart/recovery from an independent shell if Gateway carries the current AI connection.

## Required topology and implementation checks

Use a dedicated full-host Gateway domain with auth: session and a numeric loopback Gitea upstream (typically http://127.0.0.1:3031). Never expose the Gitea listener directly or substitute auth: public. The issuer may share the Gateway route host under a disjoint /oidc subtree if supported. For a trusted reverse proxy, configure exact ingress peer addresses and both HTTPS origins, isolate the HTTP hop, preserve Host and URI, and strip untrusted forwarding headers at the edge. For other connectivity modes follow the installed Gateway documentation; stop if the required session/OIDC topology is unsupported.

Verify that Gateway forwards the external Host and synthesizes X-Forwarded-Proto: https from the authenticated ingress context for the Gitea session route. Do not trust arbitrary incoming forwarding headers. This behavior was identified as requiring a Gateway adjustment; verify the installed implementation and tests before proceeding, and request a code fix if absent. An earlier investigation also claimed public-only domain support, which conflicts with deployed session Viewer support; use the current version rather than that claim.

Example only (replace with your own hostnames):
- issuer: https://gateway.example.com/oidc
- Gitea browser origin: https://gitea.example.com
- internal Gitea: http://127.0.0.1:3031

## Configure

Use the installed CLI help and service lifecycle commands. The Gateway OIDC documentation requires stopping Gateway for OIDC writes and starting it again; coordinate downtime and do not terminate the only available control channel.

1. Configure DNS/TLS/ingress and trusted origins as appropriate; register the full-host session domain. Verify unauthenticated access is denied.
2. In persistent Gitea app.ini, set [server] ROOT_URL to the external HTTPS URL with trailing slash and PUBLIC_URL_DETECTION=auto. Keep the existing listen address, port, storage, and internal service URL. LOCAL_ROOT_URL is Gitea's own internal URL (normally container localhost:3000), not the Worker endpoint; do not set it to the host loopback port.
3. Under [oauth2_client], set ENABLE_AUTO_REGISTRATION=false and ACCOUNT_LINKING=login. Preserve local second-factor policy. Restart Gitea using its managed lifecycle.
4. Enable Gateway OIDC and register a dedicated confidential client. Example Gateway binary commands (check installed CLI wrapper and config path):

   ```sh
   lumiqo-gateway oidc enable --issuer https://gateway.example.com/oidc
   lumiqo-gateway oidc client add --id gitea --gitea-compatibility \
     --redirect-uri https://gitea.example.com/user/oauth2/lumiqot/callback
   ```

   Capture the generated client secret privately; never include it in chat, logs, issues or repositories. Keep strict PKCE defaults for other clients. The Gitea compatibility exception is specific to its confidential client and requires Gateway callback code/state/session binding and replay prevention.
5. Configure a Gitea OAuth2 authentication source named lumiqot, provider OpenID Connect, client ID and secret from registration, discovery URL at the issuer plus /.well-known/openid-configuration, scopes openid profile, external identity claim sub. Use the installed Gitea admin CLI or authenticated admin UI; check flags for the actual version. Do not bypass certificate validation or local 2FA. Link the existing account through authenticated login; do not auto-create accounts.
6. Start/reload services as required. Issue a Gateway one-time session URL for the Gitea host and /user/login. Start OAuth from the Gitea login page. Treat the one-time URL as a credential and deliver only to the authorized user.

## Verify before declaring success

- External HTTPS, issuer discovery, exact HTTPS callback, existing-account linking and fresh-browser login.
- Unauthenticated Gitea access denied; no direct public listener; reject invalid state, replayed code, mismatched Gateway session and invalid client secret. Confirm TLS validation and that other clients still require PKCE S256.
- Internal PAT API, clone/fetch/push and LFS upload/download/verify on a disposable test repository. Inspect LFS batch actions download/upload/verify href values: normal internal local-storage requests must remain loopback HTTP. Do not assume fixing the batch endpoint alone fixes object transfers.
- External browser links and redirects use HTTPS. Test Viewer and relevant Workflow installer/SDK operations; verify gitea-status.url and Worker internal URL remain loopback.
- Confirm setup/restart preserves configuration; avoid destructive rebuild tests on production data. Check existing Gateway routes remain operational.

Gitea 28.4.0 generates many URLs from request Host and scheme in auto mode. never and legacy modes can instead use external ROOT_URL for internal requests. Some API URLs (including pagination Link headers) are ROOT_URL-based even in auto mode. Current Worker, Viewer and Workflow implementations generally construct internal URLs themselves; recheck on upgrades. External Issue URLs in /ai needs may not be recognized; use supported short references until explicitly implemented.

## Persistence and rollback

Existing managed app.ini is preserved by normal setup, restart and container recreation with retained data, according to the source investigation. Fresh data or a missing app.ini restores the default internal ROOT_URL. Keep secure backups and repeat this procedure after a fresh rebuild. Do not change Worker giteaURL(), gitea-status.url, credential helper or Git/LFS endpoints to the external URL. A new Worker public_url setting is not required for this manual approach.

On failure, close the external route, restore the previous Gitea and Gateway configuration, remove only the newly created OAuth source/client as appropriate, restart services and recheck baseline internal operations. Preserve existing credentials and unrelated routes. Report any remaining failures and manual DNS/TLS steps. Do not claim successful deployment without actual tests.
