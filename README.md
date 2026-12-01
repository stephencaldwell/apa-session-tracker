# APA Session Tracker

Go server + SQLite for the team dues/attendance tracker. The page in `web/` is embedded in the binary.

```
go build -o apa . && ./apa            # http://localhost:8080, data in ./apa.db
```

Flags / env: `-addr` (`APA_ADDR`, default `:8080`), `-db` (`APA_DB`, default `apa.db`).
Set `APA_PASSWORD` (and optionally `APA_USER`, default `captain`) to require HTTP basic auth for the whole site.

The page footer shows the version (`git describe --tags`, or `dev` before the first tag) and the commit. The Docker build stamps both from the checkout's `.git`; pass `--build-arg VERSION=… --build-arg COMMIT=…` to override. A plain `go build` shows `dev` plus the commit Go records.

A new database is seeded with the sample "Rack Attack" roster; any edit clears the sample banner.

## API (every call returns the full state JSON)

| Method | Path | Body |
|---|---|---|
| GET | `/api/state` | |
| PUT | `/api/settings` | any of `team, session, start, weeks, dues, rule` |
| POST | `/api/players` | `{name}` |
| PATCH / DELETE | `/api/players/{id}` | `{name}` |
| PUT | `/api/marks/{playerId}/{week}` | `{played, paid}` |
| PUT | `/api/credits/{playerId}/{week}` | `{amount}`: extra paid on that night, credited toward future dues; `0` removes it |
| DELETE | `/api/marks` | clears every mark and extra payment |
| POST | `/api/weeks/{week}/pay-all` | |
| PUT | `/api/weeks/{week}/extra` | `{amount, note}`: extra owed by each player who played that week (forfeit/ghost fee); `0` removes it |
| DELETE | `/api/weeks/{week}` | clears that week's marks and extra payments |

## Docker

```
docker build -t apa . && docker run -d --name apa -v apa-data:/data -p 8080:8080 apa
```

nginx: replace the `root /var/www/apa` block with `proxy_pass http://apa:8080;` (as in the mango config).

## Releasing

`.github/workflows/release.yml` runs when a GitHub release is published (or manually from the Actions tab). It SSHes into `stephencaldwell.com`, runs `git pull --ff-only` in `/home/stephen/web/apa-session-tracker`, then runs `docker compose up -d --build --force-recreate apa` from `/home/stephen/web`.

Repository secrets (Settings → Secrets and variables → Actions):

| Secret | Value |
|---|---|
| `DEPLOY_SSH_KEY` | Private key of a deploy keypair whose public key is in the server's `~/.ssh/authorized_keys` |
| `DEPLOY_KNOWN_HOSTS` | Output of `ssh-keyscan stephencaldwell.com` (check it against the server's real host keys) |
| `DEPLOY_USER` | Optional, defaults to `stephen` |

The compose file in `/home/stephen/web` needs an `apa` service built from the checkout, on the same network as nginx, for example:

```yaml
  apa:
    build: ./apa-session-tracker
    restart: unless-stopped
    environment:
      APA_PASSWORD: ${APA_PASSWORD}
    volumes:
      - apa-data:/data
# and under the top-level volumes: key
#   apa-data:
```
