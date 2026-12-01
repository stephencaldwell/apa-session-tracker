# APA Session Tracker

Go server + SQLite for the team dues/attendance tracker. The page in `web/` is embedded in the binary.

```
go build -o apa . && ./apa            # http://localhost:8080, data in ./apa.db
```

Flags / env: `-addr` (`APA_ADDR`, default `:8080`), `-db` (`APA_DB`, default `apa.db`).
Set `APA_PASSWORD` (and optionally `APA_USER`, default `captain`) to require a sign-in for changes. Anyone can still open the site and see a read-only view: no Setup tab, and no Played/Paid toggles or other buttons that change data. **Sign in to edit** goes to `/login`, where the browser asks for the user and password (HTTP basic auth) and then keeps sending them for the rest of the browser session. Changes made without them get `401`. Without `APA_PASSWORD` the site is fully editable by anyone.

The page footer shows the version (`git describe --tags`, or `dev` before the first tag) and the commit. The Docker build stamps both from the checkout's `.git`; pass `--build-arg VERSION=… --build-arg COMMIT=…` to override. A plain `go build` shows `dev` plus the commit Go records.

A new database is seeded with the sample "Rack Attack" roster; any edit clears the sample banner.

## API (every call returns the full state JSON)

The state includes `editable`: whether this request may make changes. With `APA_PASSWORD` set, everything except `GET` needs basic auth.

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

## Commit messages

Every commit on `main` must be a [Conventional Commit](https://www.conventionalcommits.org/): `type(optional-scope)!: description`, with type one of `feat fix perf refactor docs style test build ci chore revert`. The **Conventional commits** workflow (`.github/workflows/commit-check.yml`) checks every commit in a PR into `main`, and the PR title (which becomes the commit message on a squash merge). It also re-checks anything pushed straight to `main`. Merge commits made by GitHub are skipped. To block merging until it passes, make **Conventional commits / check** a required status check for `main` (Settings → Branches).

Check a branch locally before pushing:

```
.github/scripts/check-commits.sh origin/main..HEAD
```

## Releasing

Releases are manual: Actions → **Release** → Run workflow (`.github/workflows/release.yml`). It takes the commits on `main` since the last `vX.Y.Z` tag, works out the next version, tags the current tip of `main` and publishes a GitHub release with notes grouped by commit type. If nothing has landed since the last release, it does nothing. Tick **deploy** when running it to deploy the new release straight afterwards; the Deploy workflow then runs as a second job in the same run, and is skipped if no release was made.

| Commits since last release include | Bump | Example |
|---|---|---|
| `type!: …` or a `BREAKING CHANGE:` footer | major | `v1.4.2` → `v2.0.0` |
| `feat: …` / `feat(scope): …` | minor | `v1.4.2` → `v1.5.0` |
| only other types (`fix:`, `chore:`, `docs:`, …) | patch | `v1.4.2` → `v1.4.3` |

The version logic lives in `.github/scripts/next-version.sh`.

## Deploying

Deploys run from the Release workflow's **deploy** option, or on their own: Actions → **Deploy** → Run workflow (`.github/workflows/deploy.yml`). Leave the version blank to deploy the latest release tag, enter a tag such as `v1.2.0` to deploy (or roll back to) that release, or enter `main` to deploy the tip of `main`. It SSHes into `stephencaldwell.com`, checks out that version in `/home/stephen/web/apa-session-tracker`, then runs `docker compose up -d --build --force-recreate apa` from `/home/stephen/web`.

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
