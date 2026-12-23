# Security

## Reporting a vulnerability

Do not open a public issue. Use GitHub's private reporting, in the **Security** tab of the repository, then **Report a vulnerability**. We acknowledge reports within 7 days. Only the latest published version receives fixes.

## Threat model

tack runs on the server with the rights of the account that starts it. Between two deployments, only `tack door` and `tack follow` keep a process running, if you start them. Only `tack door` opens a port.

### Pushing to the deployed branch means running code on the server

`tack.yml` describes arbitrary shell commands, and tack runs them: that is its purpose, like a CI. Anyone who can change `tack.yml`, a script it calls or a `Dockerfile` on the deployed branch can therefore run code on the server, at the next `tack deploy --pull`. With `tack follow`, this happens on its own within a minute of the push, with nobody to confirm.

- Protect the deployed branch: mandatory review, no direct push.
- Deploy with a dedicated account (for example `deployer`), member of the `tack` group, with no rights beyond what the steps require.

### The docker group is equivalent to root

A member of the `docker` group can start a container that mounts `/` of the server. If the steps use Docker, the deployment account is root in practice. tack adds nobody to the `docker` group and offers no mitigation: this is a property of Docker. Rootless Docker reduces the risk, but tack does not officially support it for now.

### Root is discouraged

As root, tack warns and waits 5 seconds before deploying, long enough to cancel; `--allow-root` skips the wait. `tack door` and `tack follow` refuse root without `--allow-root`. A dedicated account limits the damage of a badly written step.

### Secrets

- Secrets go into `env_file`, outside the repository, with mode `0600` or `0640` (`root:tack`). tack refuses an `env_file` readable by everyone (on Windows: by `Everyone`, `Authenticated Users` or `Users`). It warns if the file is in the repository without being ignored by Git.
- `tack.local.yml` can only set `env_file`, never a step or a check. Protect it like `tack.yml`: whoever can write it chooses the secrets of the next deployment.
- On Windows, each step is written to a temporary file of the account while it runs. A secret read with `$env:NAME` is not in it.
- In `tack.yml`, refer to them with `${VARIABLE}`. tack warns when a notification URL or token is hard-coded.
- Any value of `env_file` of at least 6 characters is replaced with `***` in the console, the logs, the history and the notifications. **This is a last line of defence**: an encoded (base64, URL-encoded), split or transformed value is not recognised. Do not print secrets in your steps.
- Network errors of checks and notifications never quote the URL called, which often contains a token.

### Lock and history

A system lock prevents two simultaneous deployments of the same project. On Linux, the history, in `/var/lib/tack` (`root:tack 2770`), can be read and changed by every member of the `tack` group: only give this group to accounts that deploy. On macOS and Windows, it is in the home directory of the account that deploys, closed to the others.

### Who deployed

`tack status` and `tack history` show `@account`: the account, established by the system. `USER=other tack deploy` changes nothing. If a record was rewritten by another account, tack shows `⚠ file written by @account` (not on Windows, where the history belongs to a single account). The limits:

- The `(ci)` and `(follow)` mentions come from the `$CI` and `$TACK_ORIGIN` variables: they are declared, not proven. The account shown next to it remains reliable.
- Several people sharing one account, `deployer` for example, cannot be told apart. Give CI its own account.
- A member of the `tack` group can delete a record, and root can change anything. For lasting evidence, send notifications off the server.

### HTTP checks

HTTP checks do not follow redirects and never go through a proxy. `insecure: true` disables TLS verification; keep it for a local service with a self-signed certificate.

### Signed webhooks

With `secret`, each webhook carries the header `X-Tack-Signature: sha256=<hex HMAC-SHA256 of the body>`. The receiver must recompute the signature over the **raw** body, before any JSON decoding, and compare it **in constant time**:

```go
mac := hmac.New(sha256.New, []byte(secret))
mac.Write(body)
expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
if !hmac.Equal([]byte(expected), []byte(r.Header.Get("X-Tack-Signature"))) {
	http.Error(w, "invalid signature", http.StatusUnauthorized)
	return
}
```

```python
expected = "sha256=" + hmac.new(secret, body, hashlib.sha256).hexdigest()
if not hmac.compare_digest(expected, request.headers["X-Tack-Signature"]):
    abort(401)
```

The signature does not protect against replay. To protect yourself, refuse a `deployment_id` already seen for the same `event`.

### Installation

`tack update` refuses any version not signed by the publishing key, which is built into the binary. It also checks that the received binary announces the requested version: an old signed version cannot pass for a new one. Redirects outside HTTPS are refused. The interface queries `github.com` each time it opens, without sending anything about the server or its projects; `TACK_NO_UPDATE_CHECK=1` disables this lookup.

`curl -fsSL https://tack.naosis.me/install.sh | sh` and `irm https://tack.naosis.me/install.ps1 | iex` trust `tack.naosis.me` and GitHub. The scripts check the SHA-256 sum of the binaries and, if `minisign` is installed, the signature of `SHA256SUMS`. To trust neither of them, read the script and check its signature before running it, or install by hand: see the [README](README.md#manual-installation).
